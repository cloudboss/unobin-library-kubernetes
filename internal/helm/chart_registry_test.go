package helm

import (
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/opencontainers/go-digest"
	"github.com/opencontainers/image-spec/specs-go"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/registry"
)

type registryFixture struct {
	server   *httptest.Server
	charts   map[string]*chart.Chart
	ca       string
	mu       sync.Mutex
	requests []string
}

func newRegistryFixture(t *testing.T, authenticated bool) *registryFixture {
	t.Helper()
	fixture := &registryFixture{charts: map[string]*chart.Chart{}}
	blobs, manifests := map[string][]byte{}, map[string][]byte{}
	for _, version := range []string{"1.0.0", "1.1.0", "2.0.0-beta.1"} {
		ch, _, archive := chartArchive(t, version)
		fixture.charts[version] = ch
		config, err := json.Marshal(ch.Metadata)
		require.NoError(t, err)
		configDigest, chartDigest := digest.FromBytes(config), digest.FromBytes(archive)
		manifest := ocispec.Manifest{
			Versioned: specs.Versioned{SchemaVersion: 2}, MediaType: ocispec.MediaTypeImageManifest,
			Config: ocispec.Descriptor{
				MediaType: registry.ConfigMediaType, Digest: configDigest, Size: int64(len(config)),
			},
			Layers: []ocispec.Descriptor{{
				MediaType: registry.ChartLayerMediaType, Digest: chartDigest,
				Size: int64(len(archive)),
			}},
		}
		data, err := json.Marshal(manifest)
		require.NoError(t, err)
		blobs[configDigest.String()], blobs[chartDigest.String()] = config, archive
		manifests[version], manifests[digest.FromBytes(data).String()] = data, data
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fixture.mu.Lock()
		fixture.requests = append(fixture.requests, r.Method+" "+r.URL.Path)
		fixture.mu.Unlock()
		if authenticated {
			user, password, ok := r.BasicAuth()
			if !ok || user != "user" || password != "private-password" {
				w.Header().Set("WWW-Authenticate", `Basic realm="chart-registry"`)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
		}
		if r.URL.Path == "/v2/" {
			_, _ = w.Write([]byte("{}"))
			return
		}
		if r.URL.Path == "/v2/charts/application/tags/list" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": "charts/application", "tags": []string{"1.0.0", "1.1.0", "2.0.0-beta.1"},
			})
			return
		}
		var data []byte
		if after, ok := strings.CutPrefix(r.URL.Path, "/v2/charts/application/manifests/"); ok {
			data = manifests[after]
			w.Header().Set("Content-Type", ocispec.MediaTypeImageManifest)
		} else if after, ok := strings.CutPrefix(r.URL.Path, "/v2/charts/application/blobs/"); ok {
			data = blobs[after]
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
	})
	fixture.server = httptest.NewTLSServer(handler)
	t.Cleanup(fixture.server.Close)
	fixture.ca = filepath.Join(t.TempDir(), "registry-ca.pem")
	require.NoError(t, os.WriteFile(fixture.ca, pem.EncodeToMemory(&pem.Block{
		Type: "CERTIFICATE", Bytes: fixture.server.Certificate().Raw,
	}), 0600))
	return fixture
}

func TestPrepareChartOCI(t *testing.T) {
	client := chartClient(t)
	for _, authenticated := range []bool{false, true} {
		fixture := newRegistryFixture(t, authenticated)
		repository := "oci://" + strings.TrimPrefix(fixture.server.URL, "https://") + "/charts"
		for _, tt := range []struct {
			name, want string
			version    *string
			devel      *bool
			full       bool
		}{
			{name: "repository stable", want: "1.1.0"},
			{name: "full exact", version: new("1.0.0"), full: true, want: "1.0.0"},
			{name: "development", devel: new(true), want: "2.0.0-beta.1"},
		} {
			t.Run(fmt.Sprintf("%t/%s", authenticated, tt.name), func(t *testing.T) {
				options := ChartOptions{
					Chart: "application", Repository: &repository, Version: tt.version,
					Devel: tt.devel, RepositoryCAFile: &fixture.ca,
				}
				if tt.full {
					options.Chart, options.Repository = repository+"/application", nil
				}
				if authenticated {
					options.RepositoryUsername = new("user")
					options.RepositoryPassword = new("private-password")
				}
				configuration, err := client.ActionConfiguration()
				require.NoError(t, err)
				ch, _, err := PrepareChart(client, configuration, options)
				require.NoError(t, err)
				require.Equal(t, fixture.charts[tt.want], ch)
			})
		}
		if !authenticated {
			continue
		}
		for _, password := range []string{"", "wrong-private-password"} {
			configuration, err := client.ActionConfiguration()
			require.NoError(t, err)
			ch, path, err := PrepareChart(client, configuration, ChartOptions{
				Chart: repository + "/application", Version: new("1.0.0"),
				RepositoryCAFile: &fixture.ca, RepositoryUsername: new("user"),
				RepositoryPassword: &password,
			})
			require.Error(t, err)
			require.Nil(t, ch)
			require.Empty(t, path)
			require.NotContains(t, err.Error(), "private-password")
		}
		host := strings.TrimPrefix(fixture.server.URL, "https://")
		auth := base64.StdEncoding.EncodeToString([]byte("user:private-password"))
		credentials, err := json.Marshal(map[string]any{
			"auths": map[string]any{host: map[string]string{"auth": auth}},
		})
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(client.Settings.RegistryConfig, credentials, 0600))
		configuration, err := client.ActionConfiguration()
		require.NoError(t, err)
		ch, _, err := PrepareChart(client, configuration, ChartOptions{
			Chart: repository + "/application", Version: new("1.0.0"), RepositoryCAFile: &fixture.ca,
		})
		require.NoError(t, err)
		require.Equal(t, fixture.charts["1.0.0"], ch)
		stored, err := os.ReadFile(client.Settings.RegistryConfig)
		require.NoError(t, err)
		require.Equal(t, credentials, stored)
		fixture.mu.Lock()
		requests := append([]string(nil), fixture.requests...)
		fixture.mu.Unlock()
		require.Contains(t, requests, "GET /v2/charts/application/tags/list")
		require.Contains(t, requests, "GET /v2/charts/application/manifests/1.0.0")
		for _, request := range requests {
			require.True(t, strings.HasPrefix(request, "GET ") || strings.HasPrefix(request, "HEAD "))
		}
	}
}

func TestPrepareChartOCIPlainHTTPAndInsecureTLS(t *testing.T) {
	client := chartClient(t)
	tlsFixture := newRegistryFixture(t, false)
	tlsRepo := "oci://" + strings.TrimPrefix(tlsFixture.server.URL, "https://") + "/charts"
	configuration, err := client.ActionConfiguration()
	require.NoError(t, err)
	ch, _, err := PrepareChart(client, configuration, ChartOptions{
		Chart: "application", Repository: &tlsRepo, Version: new("1.0.0"),
		InsecureSkipTLSVerify: new(true),
	})
	require.NoError(t, err)
	require.Equal(t, tlsFixture.charts["1.0.0"], ch)

	plainServer := httptest.NewServer(tlsFixture.server.Config.Handler)
	t.Cleanup(plainServer.Close)
	plainRepo := "oci://" + strings.TrimPrefix(plainServer.URL, "http://") + "/charts"
	configuration, err = client.ActionConfiguration()
	require.NoError(t, err)
	ch, _, err = PrepareChart(client, configuration, ChartOptions{
		Chart: "application", Repository: &plainRepo, Version: new("1.0.0"),
		PlainHTTP: new(true),
	})
	require.NoError(t, err)
	require.Equal(t, tlsFixture.charts["1.0.0"], ch)
}
