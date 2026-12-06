package helm

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/provenance"
	"helm.sh/helm/v3/pkg/repo"
	"sigs.k8s.io/yaml"
)

func chartArchive(t *testing.T, version string) (*chart.Chart, string, []byte) {
	t.Helper()
	loaded, err := loader.Load("testdata/charts/application")
	require.NoError(t, err)
	loaded.Metadata.Version = version
	path, err := chartutil.Save(loaded, t.TempDir())
	require.NoError(t, err)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	loaded, err = loader.Load(path)
	require.NoError(t, err)
	return loaded, path, data
}

func TestPrepareChartArchiveNamedIndex(t *testing.T) {
	for _, source := range []string{"direct", "repository"} {
		t.Run(source, func(t *testing.T) {
			client := chartClient(t)
			want, _, archive := chartArchive(t, "1.0.0")
			index := repo.NewIndexFile()
			require.NoError(t, index.MustAdd(want.Metadata, "charts/index.yaml", "", ""))
			indexData, err := yaml.Marshal(index)
			require.NoError(t, err)
			var requests []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests = append(requests, r.URL.Path)
				switch r.URL.Path {
				case "/index.yaml":
					_, _ = w.Write(indexData)
				case "/charts/index.yaml":
					_, _ = w.Write(archive)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			options := ChartOptions{Chart: server.URL + "/charts/index.yaml"}
			wantRequests := []string{"/charts/index.yaml"}
			if source == "repository" {
				options = ChartOptions{Chart: "application", Repository: &server.URL}
				wantRequests = []string{"/index.yaml", "/charts/index.yaml"}
			}
			configuration, err := client.ActionConfiguration()
			require.NoError(t, err)
			got, path, err := PrepareChart(client, configuration, options)
			require.NoError(t, err)
			require.Equal(t, want, got)
			require.Equal(t, filepath.Join(client.Settings.RepositoryCache, "index.yaml"), path)
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, archive, data)
			require.Equal(t, wantRequests, requests)
		})
	}
}

func TestPrepareChartRepositoryVersions(t *testing.T) {
	client := chartClient(t)
	index := repo.NewIndexFile()
	archives := map[string][]byte{}
	charts := map[string]*chart.Chart{}
	for _, version := range []string{"1.0.0", "1.1.0", "2.0.0-beta.1"} {
		ch, path, data := chartArchive(t, version)
		require.NoError(t, index.MustAdd(ch.Metadata, filepath.Base(path), "", ""))
		archives["/"+filepath.Base(path)], charts[version] = data, ch
	}
	index.SortEntries()
	indexData, err := yaml.Marshal(index)
	require.NoError(t, err)
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.Path)
		user, password, ok := r.BasicAuth()
		if !ok || user != "user" || password != "private-password" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/index.yaml" {
			_, _ = w.Write(indexData)
			return
		}
		if data, ok := archives[r.URL.Path]; ok {
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	for _, tt := range []struct {
		name, want string
		version    *string
		devel      *bool
	}{
		{name: "default stable", want: "1.1.0"},
		{name: "exact", version: new(" 1.0.0 "), want: "1.0.0"},
		{name: "range", version: new("<1.1.0"), want: "1.0.0"},
		{name: "development", devel: new(true), want: "2.0.0-beta.1"},
		{name: "explicit wins", version: new("1.0.0"), devel: new(true), want: "1.0.0"},
		{name: "whitespace", version: new(" "), devel: new(true), want: "1.1.0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			configuration, err := client.ActionConfiguration()
			require.NoError(t, err)
			ch, _, err := PrepareChart(client, configuration, ChartOptions{
				Chart: "application", Repository: &server.URL, Version: tt.version, Devel: tt.devel,
				RepositoryUsername: new("user"), RepositoryPassword: new("private-password"),
			})
			require.NoError(t, err)
			require.Equal(t, charts[tt.want], ch)
		})
	}
	configuration, err := client.ActionConfiguration()
	require.NoError(t, err)
	ch, _, err := PrepareChart(client, configuration, ChartOptions{
		Chart: server.URL + "/application-1.0.0.tgz", Version: new("impossible"),
		RepositoryUsername: new("user"), RepositoryPassword: new("private-password"),
	})
	require.NoError(t, err)
	require.Equal(t, charts["1.0.0"], ch)
	require.Equal(t, []string{
		"/index.yaml", "/application-1.1.0.tgz", "/index.yaml", "/application-1.0.0.tgz",
		"/index.yaml", "/application-1.0.0.tgz", "/index.yaml", "/application-2.0.0-beta.1.tgz",
		"/index.yaml", "/application-1.0.0.tgz", "/index.yaml", "/application-1.1.0.tgz",
		"/application-1.0.0.tgz",
	}, requests)
	_, _, err = PrepareChart(client, configuration, ChartOptions{
		Chart: "application", Repository: &server.URL,
		RepositoryUsername: new("user"), RepositoryPassword: new("wrong-private-password"),
	})
	require.Error(t, err)
	require.NotContains(t, err.Error(), "private-password")
}

func TestPrepareChartNamedRepositoryAndConcurrentCache(t *testing.T) {
	client := chartClient(t)
	original, path, archive := chartArchive(t, "1.0.0")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/application-1.0.0.tgz", r.URL.Path)
		_, _ = w.Write(archive)
	}))
	defer server.Close()
	index := repo.NewIndexFile()
	require.NoError(t, index.MustAdd(original.Metadata, filepath.Base(path), server.URL, ""))
	require.NoError(t, os.MkdirAll(client.Settings.RepositoryCache, 0755))
	require.NoError(t, index.WriteFile(
		filepath.Join(client.Settings.RepositoryCache, "named-index.yaml"), 0600,
	))
	repositories := repo.NewFile()
	repositories.Update(&repo.Entry{Name: "named", URL: server.URL})
	require.NoError(t, repositories.WriteFile(client.Settings.RepositoryConfig, 0600))
	type result struct {
		chart *chart.Chart
		err   error
	}
	results := make(chan result, 8)
	var group sync.WaitGroup
	for i := range 8 {
		group.Go(func() {
			configuration, err := client.ActionConfiguration()
			if err != nil {
				results <- result{err: err}
				return
			}
			name := "application"
			if i%2 == 0 {
				name = "named/application"
			}
			ch, _, err := PrepareChart(client, configuration, ChartOptions{
				Chart: name, Repository: new("named"),
			})
			results <- result{chart: ch, err: err}
		})
	}
	group.Wait()
	close(results)
	for result := range results {
		require.NoError(t, result.err)
		require.Equal(t, original, result.chart)
	}
	data, err := os.ReadFile(filepath.Join(client.Settings.RepositoryCache, filepath.Base(path)))
	require.NoError(t, err)
	require.Equal(t, archive, data)
}

func TestPrepareChartCrossOriginCredentials(t *testing.T) {
	client := chartClient(t)
	original, path, archive := chartArchive(t, "1.0.0")
	var authorizations []string
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorizations = append(authorizations, r.Header.Get("Authorization"))
		_, _ = w.Write(archive)
	}))
	defer destination.Close()
	index := repo.NewIndexFile()
	require.NoError(t, index.MustAdd(original.Metadata, filepath.Base(path), destination.URL, ""))
	data, err := yaml.Marshal(index)
	require.NoError(t, err)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		require.True(t, ok)
		require.Equal(t, "user", user)
		require.Equal(t, "private-password", password)
		_, _ = w.Write(data)
	}))
	defer origin.Close()
	for _, forward := range []bool{false, true} {
		configuration, err := client.ActionConfiguration()
		require.NoError(t, err)
		ch, _, err := PrepareChart(client, configuration, ChartOptions{
			Chart: "application", Repository: &origin.URL, PassCredentials: &forward,
			RepositoryUsername: new("user"), RepositoryPassword: new("private-password"),
		})
		require.NoError(t, err)
		require.Equal(t, original, ch)
	}
	require.Equal(t, []string{"", "Basic dXNlcjpwcml2YXRlLXBhc3N3b3Jk"}, authorizations)
}

func TestPrepareChartTLSAndVerification(t *testing.T) {
	client := chartClient(t)
	original, archivePath, archive := chartArchive(t, "1.0.0")
	entity, err := openpgp.NewEntity("Helm", "", "helm@example.test", nil)
	require.NoError(t, err)
	var privateKeys bytes.Buffer
	require.NoError(t, entity.SerializePrivate(&privateKeys, nil))
	signingKey := filepath.Join(t.TempDir(), "signing-key.gpg")
	require.NoError(t, os.WriteFile(signingKey, privateKeys.Bytes(), 0600))
	signatory, err := provenance.NewFromKeyring(signingKey, "Helm")
	require.NoError(t, err)
	signature, err := signatory.ClearSign(archivePath)
	require.NoError(t, err)
	var keys bytes.Buffer
	require.NoError(t, entity.Serialize(&keys))
	dir := t.TempDir()
	keyring := filepath.Join(dir, "keyring.gpg")
	require.NoError(t, os.WriteFile(keyring, keys.Bytes(), 0600))
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NotEmpty(t, r.TLS.PeerCertificates)
		if filepath.Ext(r.URL.Path) == ".prov" {
			_, _ = w.Write([]byte(signature))
		} else {
			_, _ = w.Write(archive)
		}
	})
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert, MinVersion: tls.VersionTLS12}
	server.StartTLS()
	defer server.Close()
	certificate := server.TLS.Certificates[0]
	caFile, certFile, keyFile := filepath.Join(dir, "ca.pem"), filepath.Join(dir, "cert.pem"),
		filepath.Join(dir, "key.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]})
	require.NoError(t, os.WriteFile(caFile, certPEM, 0600))
	require.NoError(t, os.WriteFile(certFile, certPEM, 0600))
	keyDER, err := x509.MarshalPKCS8PrivateKey(certificate.PrivateKey)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(keyFile,
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0600,
	))
	options := ChartOptions{
		Chart: server.URL + "/application-1.0.0.tgz", Verify: new(true), Keyring: &keyring,
		RepositoryCAFile: &caFile, RepositoryCertFile: &certFile, RepositoryKeyFile: &keyFile,
	}
	configuration, err := client.ActionConfiguration()
	require.NoError(t, err)
	ch, _, err := PrepareChart(client, configuration, options)
	require.NoError(t, err)
	require.Equal(t, original, ch)
	for _, change := range []func(*ChartOptions){
		func(o *ChartOptions) { o.RepositoryCAFile = new("missing-private-ca") },
		func(o *ChartOptions) { o.RepositoryCAFile = &keyFile },
		func(o *ChartOptions) { o.RepositoryKeyFile = new("missing-private-key") },
		func(o *ChartOptions) { o.Keyring = new("missing-private-keyring") },
	} {
		bad := options
		change(&bad)
		ch, path, err := PrepareChart(client, configuration, bad)
		require.Error(t, err)
		require.Nil(t, ch)
		require.Empty(t, path)
		require.NotContains(t, err.Error(), "private-")
	}
	require.NoError(t, os.WriteFile(archivePath+".prov", []byte(signature), 0600))
	home := t.TempDir()
	t.Setenv("HOME", home)
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".gnupg"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".gnupg", "pubring.gpg"), keys.Bytes(), 0600))
	ch, _, err = PrepareChart(client, configuration, ChartOptions{
		Chart: archivePath, Verify: new(true),
	})
	require.NoError(t, err)
	require.Equal(t, original, ch)
	ch, _, err = PrepareChart(client, configuration, ChartOptions{
		Chart: archivePath, Verify: new(true), Keyring: &keyring,
	})
	require.NoError(t, err)
	require.Equal(t, original, ch)
	require.NoError(t, os.WriteFile(archivePath+".prov", []byte("bad private-signature"), 0600))
	_, _, err = PrepareChart(client, configuration, ChartOptions{
		Chart: archivePath, Verify: new(true), Keyring: &keyring,
	})
	require.Error(t, err)
	require.NotContains(t, err.Error(), "private-signature")
}

func TestPrepareChartHTTPInsecureSkipTLS(t *testing.T) {
	client := chartClient(t)
	want, archivePath, archive := chartArchive(t, "1.0.0")
	index := repo.NewIndexFile()
	require.NoError(t, index.MustAdd(want.Metadata, filepath.Base(archivePath), "", ""))
	indexData, err := yaml.Marshal(index)
	require.NoError(t, err)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.yaml" {
			_, _ = w.Write(indexData)
			return
		}
		_, _ = w.Write(archive)
	}))
	defer server.Close()
	configuration, err := client.ActionConfiguration()
	require.NoError(t, err)
	got, _, err := PrepareChart(client, configuration, ChartOptions{
		Chart: "application", Repository: &server.URL, InsecureSkipTLSVerify: new(true),
	})
	require.NoError(t, err)
	require.Equal(t, want, got)
}
