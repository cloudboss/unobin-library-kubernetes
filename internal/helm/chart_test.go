package helm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"

	config "github.com/cloudboss/unobin-library-kubernetes/config/helm"
)

func chartClient(t *testing.T) *Client {
	t.Helper()
	helmEnvironment(t)
	dir := t.TempDir()
	client, err := NewClient(&config.Configuration{
		RepositoryCache:      new(filepath.Join(dir, "cache")),
		RepositoryConfigPath: new(filepath.Join(dir, "repositories.yaml")),
		RegistryConfigPath:   new(filepath.Join(dir, "registry.json")),
	}, "")
	require.NoError(t, err)
	return client
}

func TestPrepareLocalChart(t *testing.T) {
	client := chartClient(t)
	configuration, err := client.ActionConfiguration()
	require.NoError(t, err)
	path := "testdata/charts/application"
	original, err := loader.Load(path)
	require.NoError(t, err)
	archive, err := chartutil.Save(original, t.TempDir())
	require.NoError(t, err)
	for _, input := range []string{path, archive, " " + path + " ", "testdata/charts/empty-type"} {
		ch, resolved, err := PrepareChart(client, configuration, ChartOptions{
			Chart: input, Repository: new("https://unreachable.invalid"),
			Version: new("impossible"),
		})
		require.NoError(t, err)
		want, err := loader.Load(strings.TrimSpace(input))
		require.NoError(t, err)
		require.Equal(t, want, ch)
		abs, err := filepath.Abs(input)
		if input[0] != ' ' {
			require.NoError(t, err)
			require.Equal(t, abs, resolved)
		}
	}
}

func TestPrepareChartFailure(t *testing.T) {
	client := chartClient(t)
	configuration, err := client.ActionConfiguration()
	require.NoError(t, err)
	for _, options := range []ChartOptions{
		{Chart: "./private-secret"},
		{Chart: "testdata/charts/library"},
		{Chart: "testdata/charts/umbrella"},
		{Chart: "testdata/charts/application", Verify: new(true), Keyring: new("private-secret")},
	} {
		ch, path, err := PrepareChart(client, configuration, options)
		require.Error(t, err)
		require.Nil(t, ch)
		require.Empty(t, path)
		require.NotContains(t, err.Error(), "private-secret")
	}
}

func TestPrepareMalformedChart(t *testing.T) {
	client := chartClient(t)
	path := filepath.Join(t.TempDir(), "private-secret.tgz")
	require.NoError(t, os.WriteFile(path, []byte("private-secret"), 0600))
	configuration, err := client.ActionConfiguration()
	require.NoError(t, err)
	ch, resolved, err := PrepareChart(client, configuration, ChartOptions{Chart: path})
	require.ErrorContains(t, err, "load Helm chart")
	require.NotContains(t, err.Error(), "private-secret")
	require.Nil(t, ch)
	require.Empty(t, resolved)
}
