package helm

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/repo"
	"sigs.k8s.io/yaml"
)

func TestPrepareChartMixedRepositoryEntries(t *testing.T) {
	for _, encoding := range []string{"yaml", "json"} {
		for _, cached := range []bool{false, true} {
			t.Run(encoding+map[bool]string{false: "/downloaded", true: "/cached"}[cached],
				func(t *testing.T) {
					client := chartClient(t)
					want, archivePath, archive := chartArchive(t, "1.0.0")
					var indexData []byte
					var requests []string
					server := httptest.NewServer(http.HandlerFunc(
						func(w http.ResponseWriter, r *http.Request) {
							requests = append(requests, r.URL.Path)
							require.Equal(t, "private-query", r.URL.Query().Get("token"))
							if r.URL.Path == "/index.yaml" {
								_, _ = w.Write(indexData)
								return
							}
							_, _ = w.Write(archive)
						}))
					defer server.Close()
					index := repo.NewIndexFile()
					index.APIVersion = "other-supported-version"
					metadata := *want.Metadata
					require.NoError(t, index.MustAdd(
						&metadata, filepath.Base(archivePath), "", "",
					))
					index.Entries["application"][0].APIVersion = ""
					index.Entries["application"][0].URLs = append(
						index.Entries["application"][0].URLs, "https://unreachable.invalid/second.tgz",
					)
					index.Entries["application"] = append(index.Entries["application"],
						nil, &repo.ChartVersion{}, &repo.ChartVersion{Metadata: &chart.Metadata{
							Name: "private-metadata", Version: "private-version",
						}},
					)
					index.Entries["private-chart"] = repo.ChartVersions{nil}
					var err error
					if encoding == "json" {
						indexData, err = json.Marshal(index)
					} else {
						indexData, err = yaml.Marshal(index)
					}
					require.NoError(t, err)
					repositoryURL := server.URL + "?token=private-query"
					options := ChartOptions{Chart: "application", Repository: &repositoryURL}
					if cached {
						writeChartRepository(t, client, "named", repositoryURL, indexData)
						options = ChartOptions{Chart: "named/application"}
					}
					var logs bytes.Buffer
					previous := log.Writer()
					log.SetOutput(&logs)
					t.Cleanup(func() { log.SetOutput(previous) })
					configuration, err := client.ActionConfiguration()
					require.NoError(t, err)
					got, path, err := PrepareChart(client, configuration, options)
					require.NoError(t, err)
					require.Equal(t, want, got)
					data, err := os.ReadFile(path)
					require.NoError(t, err)
					require.Equal(t, archive, data)
					expected := []string{"/application-1.0.0.tgz"}
					if !cached {
						expected = append([]string{"/index.yaml"}, expected...)
					}
					require.Equal(t, expected, requests)
					require.Empty(t, logs.String())
					if cached {
						data, err := os.ReadFile(filepath.Join(
							client.Settings.RepositoryCache, "named-index.yaml",
						))
						require.NoError(t, err)
						require.Equal(t, indexData, data)
					}
				})
		}
	}
}

func writeChartRepository(t *testing.T, client *Client, name, address string, data []byte) {
	t.Helper()
	repositories, err := repo.LoadFile(client.Settings.RepositoryConfig)
	if errors.Is(err, os.ErrNotExist) {
		repositories = repo.NewFile()
	} else {
		require.NoError(t, err)
	}
	repositories.Update(&repo.Entry{Name: name, URL: address})
	require.NoError(t, repositories.WriteFile(client.Settings.RepositoryConfig, 0600))
	if data != nil {
		require.NoError(t, os.MkdirAll(client.Settings.RepositoryCache, 0755))
		require.NoError(t, os.WriteFile(
			filepath.Join(client.Settings.RepositoryCache, name+"-index.yaml"), data, 0600,
		))
	}
}

func TestPrepareChartNamedRepositoryScope(t *testing.T) {
	client := chartClient(t)
	want, archivePath, archive := chartArchive(t, "1.0.0")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	}))
	defer server.Close()
	index := repo.NewIndexFile()
	require.NoError(t, index.MustAdd(want.Metadata, filepath.Base(archivePath), "", ""))
	data, err := yaml.Marshal(index)
	require.NoError(t, err)
	writeChartRepository(t, client, "malformed", server.URL, []byte("private-secret: ["))
	writeChartRepository(t, client, "missing", server.URL, nil)
	writeChartRepository(t, client, "named", server.URL, data)
	configuration, err := client.ActionConfiguration()
	require.NoError(t, err)
	got, _, err := PrepareChart(client, configuration, ChartOptions{Chart: "named/application"})
	require.NoError(t, err)
	require.Equal(t, want, got)
	require.NoError(t, os.Remove(filepath.Join(client.Settings.RepositoryCache, "named-index.yaml")))
	got, path, err := PrepareChart(client, configuration, ChartOptions{Chart: "named/application"})
	require.ErrorIs(t, err, os.ErrNotExist)
	require.Nil(t, got)
	require.Empty(t, path)
}

func TestPrepareRepositoryIndex(t *testing.T) {
	data := []byte(`apiVersion: other
entries:
  application:
    - name: application
      version: 1.0.0
      description: "a\nb\u0001"
      urls: [first.tgz, second.tgz]
    - null
    - {}
    - name: private-name
      version: private-version
    - name: application
      version: 2.0.0
      dependencies:
        - {name: child, version: 1.0.0, repository: 'https://example.test'}
        - {name: child, version: 1.0.0, repository: 'https://example.test'}
      urls: [new.tgz]
`)
	index, err := prepareRepositoryIndex(data)
	require.NoError(t, err)
	want := repo.NewIndexFile()
	want.APIVersion = "other"
	want.PublicKeys = nil
	want.Entries["application"] = repo.ChartVersions{
		{Metadata: &chart.Metadata{
			Name: "application", Version: "2.0.0", APIVersion: "v1",
			Dependencies: []*chart.Dependency{
				{Name: "child", Version: "1.0.0", Repository: "https://example.test"},
				{Name: "child", Version: "1.0.0", Repository: "https://example.test"},
			},
		}, URLs: []string{"new.tgz"}},
		{Metadata: &chart.Metadata{
			Name: "application", Version: "1.0.0", APIVersion: "v1", Description: "a b",
		}, URLs: []string{"first.tgz", "second.tgz"}},
	}
	want.Generated = index.Generated
	require.Equal(t, want, index)
	selected, err := index.Get("application", "1.0.0")
	require.NoError(t, err)
	require.Equal(t, want.Entries["application"][1], selected)
	selected, err = index.Get("application", "<2")
	require.NoError(t, err)
	require.Equal(t, want.Entries["application"][1], selected)
	selected, err = index.Get("application", "")
	require.NoError(t, err)
	require.Equal(t, want.Entries["application"][0], selected)
	_, err = index.Get("application", "9")
	require.Error(t, err)
	_, err = index.Get("missing", "")
	require.Error(t, err)
	for _, data := range []string{"", "private-secret: [", "entries: {}",
		"apiVersion: v1\napiVersion: other\nentries: {}"} {
		_, err := prepareRepositoryIndex([]byte(data))
		require.Error(t, err)
	}
	index, err = prepareRepositoryIndex([]byte(
		`{"apiVersion":"v1","apiVersion":"other","entries":{}}`,
	))
	require.NoError(t, err)
	require.Equal(t, "other", index.APIVersion)
	require.Equal(t, map[string]repo.ChartVersions{}, index.Entries)
}

func TestPrepareChartDirectURLRepositoryScope(t *testing.T) {
	for _, beforeOwner := range []bool{false, true} {
		t.Run(map[bool]string{false: "owner-first", true: "bad-first"}[beforeOwner],
			func(t *testing.T) {
				client := chartClient(t)
				want, archivePath, archive := chartArchive(t, "1.0.0")
				var requests []string
				server := httptest.NewServer(http.HandlerFunc(
					func(w http.ResponseWriter, r *http.Request) {
						requests = append(requests, r.URL.Path)
						_, _ = w.Write(archive)
					}))
				defer server.Close()
				index := repo.NewIndexFile()
				require.NoError(t, index.MustAdd(
					want.Metadata, filepath.Base(archivePath), server.URL, "",
				))
				data, err := yaml.Marshal(index)
				require.NoError(t, err)
				if beforeOwner {
					writeChartRepository(t, client, "bad", server.URL, []byte("private: ["))
				}
				writeChartRepository(t, client, "owner", server.URL, data)
				if !beforeOwner {
					writeChartRepository(t, client, "bad", server.URL, []byte("private: ["))
				}
				configuration, err := client.ActionConfiguration()
				require.NoError(t, err)
				got, path, err := PrepareChart(client, configuration, ChartOptions{
					Chart: server.URL + "/application-1.0.0.tgz",
				})
				if beforeOwner {
					require.Error(t, err)
					require.NotContains(t, err.Error(), "private")
					require.Nil(t, got)
					require.Empty(t, path)
					require.Empty(t, requests)
				} else {
					require.NoError(t, err)
					require.Equal(t, want, got)
					require.Equal(t, []string{"/application-1.0.0.tgz"}, requests)
				}
			})
	}
}

func TestPrepareChartExplicitRepositoryIgnoresHostRepositories(t *testing.T) {
	client := chartClient(t)
	want, archivePath, archive := chartArchive(t, "1.0.0")
	index := repo.NewIndexFile()
	require.NoError(t, index.MustAdd(want.Metadata, filepath.Base(archivePath), "", ""))
	data, err := yaml.Marshal(index)
	require.NoError(t, err)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.yaml" {
			_, _ = w.Write(data)
			return
		}
		_, _ = w.Write(archive)
	}))
	defer server.Close()
	writeChartRepository(t, client, "uncached", "https://unused.invalid", nil)
	writeChartRepository(t, client, "corrupt", "https://broken.invalid", []byte("bad: ["))
	writeChartRepository(t, client, "plugin", "custom://unsupported.invalid", nil)
	configuration, err := client.ActionConfiguration()
	require.NoError(t, err)
	got, _, err := PrepareChart(client, configuration, ChartOptions{
		Chart: "application", Repository: &server.URL,
	})
	require.NoError(t, err)
	require.Equal(t, want, got)
}

func TestPrepareChartDependencyRefreshesInvalidCache(t *testing.T) {
	client := chartClient(t)
	want, archivePath, archive := chartArchive(t, "1.0.0")
	index := repo.NewIndexFile()
	require.NoError(t, index.MustAdd(want.Metadata, filepath.Base(archivePath), "", ""))
	index.Entries["private-name"] = repo.ChartVersions{nil}
	data, err := yaml.Marshal(index)
	require.NoError(t, err)
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.Path)
		if r.URL.Path == "/index.yaml" {
			_, _ = w.Write(data)
		} else {
			_, _ = w.Write(archive)
		}
	}))
	defer server.Close()
	writeChartRepository(t, client, "dependencies", server.URL, []byte("private-secret: ["))
	configuration, err := client.ActionConfiguration()
	require.NoError(t, err)
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })
	got, _, err := PrepareChart(client, configuration, ChartOptions{
		Chart: dependencyChart(t, server.URL), DependencyUpdate: new(true),
	})
	require.NoError(t, err)
	expected, err := json.Marshal([]*chart.Chart{want})
	require.NoError(t, err)
	actual, err := json.Marshal(got.Dependencies())
	require.NoError(t, err)
	require.JSONEq(t, string(expected), string(actual))
	require.Equal(t, []string{"/index.yaml", "/application-1.0.0.tgz"}, requests)
	require.Empty(t, logs.String())
	cache, err := os.ReadFile(filepath.Join(
		client.Settings.RepositoryCache, "dependencies-index.yaml",
	))
	require.NoError(t, err)
	prepared, err := prepareRepositoryIndex(data)
	require.NoError(t, err)
	wantCache, err := yaml.Marshal(prepared)
	require.NoError(t, err)
	require.Equal(t, wantCache, cache)
}

func TestPrepareChartRepositoryIndexFailures(t *testing.T) {
	for _, cached := range []bool{false, true} {
		for _, tt := range []struct {
			name, data, version string
		}{
			{name: "empty"},
			{name: "malformed", data: "private-secret: ["},
			{name: "gzip header", data: "\x1f\x8bprivate-secret"},
			{name: "missing api", data: "entries: {private-secret: [null]}"},
			{name: "invalid versions", data: "apiVersion: v1\nentries: {application: [null]}"},
			{name: "missing chart", data: "apiVersion: v1\nentries: {}"},
			{name: "missing urls", data: `apiVersion: v1
entries:
  application:
    - {name: application, version: 1.0.0}
`},
			{name: "no matching version", version: "9", data: `apiVersion: v1
entries:
  application:
    - {name: application, version: 1.0.0, urls: [private-secret.tgz]}
`},
		} {
			t.Run(map[bool]string{false: "downloaded/", true: "cached/"}[cached]+tt.name,
				func(t *testing.T) {
					client := chartClient(t)
					var requests []string
					server := httptest.NewServer(http.HandlerFunc(
						func(w http.ResponseWriter, r *http.Request) {
							requests = append(requests, r.URL.Path)
							_, _ = w.Write([]byte(tt.data))
						}))
					defer server.Close()
					options := ChartOptions{
						Chart: "application", Repository: &server.URL, Version: &tt.version,
					}
					if cached {
						writeChartRepository(t, client, "named", server.URL, []byte(tt.data))
						options.Chart, options.Repository = "named/application", nil
					}
					var logs bytes.Buffer
					previous := log.Writer()
					log.SetOutput(&logs)
					t.Cleanup(func() { log.SetOutput(previous) })
					configuration, err := client.ActionConfiguration()
					require.NoError(t, err)
					got, path, err := PrepareChart(client, configuration, options)
					require.Error(t, err)
					require.NotContains(t, err.Error(), "private-secret")
					require.Nil(t, got)
					require.Empty(t, path)
					require.Empty(t, logs.String())
					if cached {
						require.Empty(t, requests)
					} else {
						require.Equal(t, []string{"/index.yaml"}, requests)
					}
				})
		}
	}
}

func TestPrepareChartDependencyLoadsUnrelatedRepository(t *testing.T) {
	client := chartClient(t)
	_, _, archive := chartArchive(t, "1.0.0")
	index := []byte(`apiVersion: v1
entries:
  application:
    - {name: application, version: 1.0.0, urls: [application-1.0.0.tgz]}
`)
	requests := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.URL.Path
		switch r.URL.Path {
		case "/dependencies/index.yaml":
			_, _ = w.Write(index)
		case "/unrelated/index.yaml":
			_, _ = w.Write([]byte("entries: {private-secret: [null]}"))
		default:
			_, _ = w.Write(archive)
		}
	}))
	defer server.Close()
	address := server.URL + "/dependencies"
	writeChartRepository(t, client, "dependencies", address, nil)
	writeChartRepository(t, client, "unrelated", server.URL+"/unrelated", nil)
	configuration, err := client.ActionConfiguration()
	require.NoError(t, err)
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })
	got, path, err := PrepareChart(client, configuration, ChartOptions{
		Chart: dependencyChart(t, address), DependencyUpdate: new(true),
	})
	require.Error(t, err)
	require.Nil(t, got)
	require.Empty(t, path)
	require.NotContains(t, err.Error(), "private-secret")
	require.Empty(t, logs.String())
	close(requests)
	var actual []string
	for request := range requests {
		actual = append(actual, request)
	}
	require.ElementsMatch(t, []string{
		"/dependencies/index.yaml", "/unrelated/index.yaml",
	}, actual)
}
