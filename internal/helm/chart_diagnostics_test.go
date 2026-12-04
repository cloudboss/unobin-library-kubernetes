package helm

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/repo"
)

func TestPrepareChartRepositoryDiagnostics(t *testing.T) {
	client := chartClient(t)
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("apiVersion: v1\nentries:\n  application: [null]\n"))
	}))
	defer server.Close()
	repository, err := url.Parse(server.URL)
	require.NoError(t, err)
	repository.User = url.UserPassword("user", "private-password")
	configuration, err := client.ActionConfiguration()
	require.NoError(t, err)
	_, _, err = PrepareChart(client, configuration, ChartOptions{
		Chart: "application", Repository: new(repository.String()),
	})
	require.Error(t, err)
	require.NotContains(t, err.Error(), "private-password")
	require.NotContains(t, logs.String(), "private-password")
}

func TestPrepareChartCachedRepositoryDiagnostics(t *testing.T) {
	client := chartClient(t)
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })
	repositories := repo.NewFile()
	repositories.Update(&repo.Entry{Name: "named", URL: "https://example.invalid"})
	require.NoError(t, repositories.WriteFile(client.Settings.RepositoryConfig, 0600))
	require.NoError(t, os.MkdirAll(client.Settings.RepositoryCache, 0755))
	require.NoError(t, os.WriteFile(
		filepath.Join(client.Settings.RepositoryCache, "named-index.yaml"),
		[]byte("apiVersion: v1\nentries:\n  private-password: [null]\n"), 0600,
	))
	configuration, err := client.ActionConfiguration()
	require.NoError(t, err)
	_, _, err = PrepareChart(client, configuration, ChartOptions{Chart: "named/application"})
	require.Error(t, err)
	require.NotContains(t, err.Error(), "private-password")
	require.Empty(t, logs.String())
}

func TestPrepareChartUnsupportedSources(t *testing.T) {
	client := chartClient(t)
	configuration, err := client.ActionConfiguration()
	require.NoError(t, err)
	plugins, err := filepath.Abs("testdata/plugins")
	require.NoError(t, err)
	client.Settings.PluginsDirectory = plugins
	marker := filepath.Join(t.TempDir(), "plugin-executed")
	t.Setenv("PLUGIN_MARKER", marker)
	before := os.Environ()
	for _, options := range []ChartOptions{
		{Chart: "custom://private-secret/application"},
		{Chart: "application", Repository: new("custom://private-secret/repository")},
	} {
		ch, path, err := PrepareChart(client, configuration, options)
		require.ErrorContains(t, err, "unsupported Helm chart source scheme")
		require.NotContains(t, err.Error(), "private-secret")
		require.Nil(t, ch)
		require.Empty(t, path)
	}
	ch, path, err := PrepareChart(client, configuration, ChartOptions{
		Chart:            dependencyChart(t, "custom://private-secret/repository"),
		DependencyUpdate: new(true),
	})
	require.ErrorContains(t, err, "unsupported Helm dependency source scheme")
	require.NotContains(t, err.Error(), "private-secret")
	require.Nil(t, ch)
	require.Empty(t, path)
	require.Equal(t, before, os.Environ())
	require.NoFileExists(t, marker)
}
