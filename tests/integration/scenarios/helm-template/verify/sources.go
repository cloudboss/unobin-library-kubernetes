package main

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"github.com/opencontainers/go-digest"
	"github.com/opencontainers/image-spec/specs-go"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/registry"

	config "github.com/cloudboss/unobin-library-kubernetes/config/helm"
	kubernetes "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	helm "github.com/cloudboss/unobin-library-kubernetes/internal/helm"
)

func verifySources(ctx context.Context, build string) error {
	cache := filepath.Join(build, "source-cache")
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return err
	}
	configuration := &config.Configuration{
		Namespace:            new("default"),
		Kubernetes:           &kubernetes.Configuration{Server: new("http://127.0.0.1:1")},
		RepositoryConfigPath: new(filepath.Join(cache, "repositories.yaml")),
		RepositoryCache:      new(filepath.Join(cache, "repository")),
		RegistryConfigPath:   new(filepath.Join(cache, "registry.json")),
	}
	loaded, err := loader.Load("testdata/charts/render")
	if err != nil {
		return err
	}
	path, err := chartutil.Save(loaded, cache)
	if err != nil {
		return err
	}
	archive, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	}))
	defer server.Close()
	request := helm.TemplateDataSource{
		Chart: server.URL + "/render-1.0.0.tgz", Name: "unobin-template",
		Set: new([]helm.SetValue{{Name: "message", Value: new("original"), Type: new("string")}}),
	}
	want, err := expected("original")
	if err != nil {
		return err
	}
	out, err := request.Read(ctx, configuration)
	if err != nil {
		return fmt.Errorf("HTTP chart template: %w", err)
	}
	if !reflect.DeepEqual(want, *out) {
		return fmt.Errorf("HTTP chart render differs")
	}
	oci, ca, err := chartRegistry(loaded.Metadata, archive, cache)
	if err != nil {
		return err
	}
	defer oci.Close()
	request.Chart = "oci://" + strings.TrimPrefix(oci.URL, "https://") + "/charts/render"
	request.Version = new("1.0.0")
	request.RepositoryCAFile = &ca
	request.RepositoryUsername, request.RepositoryPassword = new("user"), new("private-canary")
	out, err = request.Read(ctx, configuration)
	if err != nil {
		return fmt.Errorf("OCI chart template: %w", err)
	}
	if !reflect.DeepEqual(want, *out) {
		return fmt.Errorf("OCI chart render differs")
	}
	program, err := filepath.Abs("testdata/programs/render")
	if err != nil {
		return err
	}
	request.Postrender = &helm.TemplatePostrender{
		BinaryPath: program, Args: new([]string{"original", "postrendered"}),
	}
	out, err = request.Read(ctx, configuration)
	if err != nil {
		return err
	}
	want.Manifest = strings.ReplaceAll(want.Manifest, "original", "postrendered")
	want.Manifests["templates/main.yaml"] = strings.ReplaceAll(
		want.Manifests["templates/main.yaml"], "original", "postrendered")
	if !reflect.DeepEqual(want, *out) {
		return fmt.Errorf("postrendered chart render differs")
	}
	return verifyDependencies(ctx, configuration, cache)
}

func chartRegistry(metadata any, archive []byte, cache string) (*httptest.Server, string, error) {
	config, err := json.Marshal(metadata)
	if err != nil {
		return nil, "", err
	}
	configDigest, chartDigest := digest.FromBytes(config), digest.FromBytes(archive)
	manifest, err := json.Marshal(ocispec.Manifest{
		Versioned: specs.Versioned{SchemaVersion: 2}, MediaType: ocispec.MediaTypeImageManifest,
		Config: ocispec.Descriptor{
			MediaType: registry.ConfigMediaType, Digest: configDigest, Size: int64(len(config)),
		},
		Layers: []ocispec.Descriptor{{
			MediaType: registry.ChartLayerMediaType, Digest: chartDigest, Size: int64(len(archive)),
		}},
	})
	if err != nil {
		return nil, "", err
	}
	blobs := map[string][]byte{configDigest.String(): config, chartDigest.String(): archive}
	manifestDigest := digest.FromBytes(manifest).String()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "user" || password != "private-canary" {
			w.Header().Set("WWW-Authenticate", `Basic realm="charts"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var data []byte
		switch {
		case r.URL.Path == "/v2/":
			data = []byte("{}")
		case r.URL.Path == "/v2/charts/render/tags/list":
			data = []byte(`{"name":"charts/render","tags":["1.0.0"]}`)
			w.Header().Set("Content-Type", "application/json")
		case strings.HasPrefix(r.URL.Path, "/v2/charts/render/manifests/"):
			ref := strings.TrimPrefix(r.URL.Path, "/v2/charts/render/manifests/")
			if ref == "1.0.0" || ref == manifestDigest {
				data = manifest
			}
			w.Header().Set("Content-Type", ocispec.MediaTypeImageManifest)
		case strings.HasPrefix(r.URL.Path, "/v2/charts/render/blobs/"):
			data = blobs[strings.TrimPrefix(r.URL.Path, "/v2/charts/render/blobs/")]
			w.Header().Set("Content-Type", "application/octet-stream")
		}
		if data == nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Docker-Content-Digest", digest.FromBytes(data).String())
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		if r.Method != http.MethodHead {
			_, _ = w.Write(data)
		}
	}))
	ca := filepath.Join(cache, "oci-ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{
		Type: "CERTIFICATE", Bytes: server.Certificate().Raw,
	}), 0o600); err != nil {
		server.Close()
		return nil, "", err
	}
	return server, ca, nil
}

func verifyDependencies(
	ctx context.Context, configuration *config.Configuration, cache string,
) error {
	root := filepath.Join(cache, "dependencies")
	if _, err := os.Stat(root); os.IsNotExist(err) {
		if err := os.CopyFS(root, os.DirFS("testdata/dependencies")); err != nil {
			return err
		}
	}
	request := helm.TemplateDataSource{
		Chart: filepath.Join(root, "parent"), Name: "unobin-template", DependencyUpdate: new(true),
	}
	out, err := request.Read(ctx, configuration)
	if err != nil {
		return fmt.Errorf("dependency template: %w", err)
	}
	want := "---\n# Source: parent/charts/child/templates/main.yaml\n" +
		"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: unobin-template-child\n"
	if !reflect.DeepEqual(&helm.TemplateDataSourceOutput{
		Manifest: want, Manifests: map[string]string{"charts/child/templates/main.yaml": want},
		Crds: []string{},
	}, out) {
		return fmt.Errorf("dependency render differs")
	}
	return nil
}
