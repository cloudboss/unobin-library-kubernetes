package helm

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/repo"
	"sigs.k8s.io/yaml"
)

func dependencyChart(t *testing.T, repository string) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.CopyFS(dir, os.DirFS("testdata/charts")))
	path := filepath.Join(dir, "umbrella")
	loaded, err := loader.Load(path)
	require.NoError(t, err)
	loaded.Metadata.Dependencies[0].Repository = repository
	data, err := yaml.Marshal(loaded.Metadata)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(path, "Chart.yaml"), data, 0600))
	return path
}

func TestPrepareChartFileDependencies(t *testing.T) {
	client := chartClient(t)
	configuration, err := client.ActionConfiguration()
	require.NoError(t, err)
	path := dependencyChart(t, "file://../application")
	ch, _, err := PrepareChart(client, configuration, ChartOptions{Chart: path})
	require.ErrorContains(t, err, "dependencies")
	require.Nil(t, ch)
	ch, resolved, err := PrepareChart(client, configuration, ChartOptions{
		Chart: path, DependencyUpdate: new(true),
	})
	require.NoError(t, err)
	require.Equal(t, path, resolved)
	want, err := loader.Load(filepath.Join(filepath.Dir(path), "application"))
	require.NoError(t, err)
	require.Equal(t, []*chart.Metadata{want.Metadata}, []*chart.Metadata{
		ch.Dependencies()[0].Metadata,
	})
	require.Equal(t, want.Templates, ch.Dependencies()[0].Templates)
	require.Equal(t, []*chart.Dependency{{
		Name: "application", Version: "1.0.0", Repository: "file://../application",
	}}, ch.Lock.Dependencies)
	lockPath := filepath.Join(path, "Chart.lock")
	lock, err := os.ReadFile(lockPath)
	require.NoError(t, err)
	archivePath := filepath.Join(path, "charts", "application-1.0.0.tgz")
	archive, err := os.ReadFile(archivePath)
	require.NoError(t, err)
	require.NoError(t, os.RemoveAll(filepath.Join(filepath.Dir(path), "application")))
	second, _, err := PrepareChart(client, configuration, ChartOptions{
		Chart: path, DependencyUpdate: new(true),
	})
	require.NoError(t, err)
	require.Equal(t, ch, second)
	gotLock, err := os.ReadFile(lockPath)
	require.NoError(t, err)
	require.Equal(t, lock, gotLock)
	gotArchive, err := os.ReadFile(archivePath)
	require.NoError(t, err)
	require.Equal(t, archive, gotArchive)
	missing := dependencyChart(t, "file://../missing-private-dependency")
	ch, resolved, err = PrepareChart(client, configuration, ChartOptions{
		Chart: missing, DependencyUpdate: new(true),
	})
	require.ErrorContains(t, err, "update Helm chart dependencies")
	require.Nil(t, ch)
	require.Empty(t, resolved)
	require.NotContains(t, err.Error(), "private-dependency")
}

func TestPrepareChartHTTPDependencies(t *testing.T) {
	client := chartClient(t)
	original, archivePath, archive := chartArchive(t, "1.0.0")
	index := repo.NewIndexFile()
	require.NoError(t, index.MustAdd(original.Metadata, filepath.Base(archivePath), "", ""))
	indexData, err := yaml.Marshal(index)
	require.NoError(t, err)
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path == "/index.yaml" {
			_, _ = w.Write(indexData)
		} else {
			_, _ = w.Write(archive)
		}
	}))
	defer server.Close()
	repositories := repo.NewFile()
	repositories.Update(&repo.Entry{Name: "dependencies", URL: server.URL})
	require.NoError(t, repositories.WriteFile(client.Settings.RepositoryConfig, 0600))
	configuration, err := client.ActionConfiguration()
	require.NoError(t, err)
	path := dependencyChart(t, server.URL)
	options := ChartOptions{Chart: path, DependencyUpdate: new(true)}
	ch, _, err := PrepareChart(client, configuration, options)
	require.NoError(t, err)
	require.Equal(t, []string{"/index.yaml", "/application-1.0.0.tgz"}, paths)
	require.Equal(t, original.Metadata, ch.Dependencies()[0].Metadata)
	require.Equal(t, original.Templates, ch.Dependencies()[0].Templates)
	paths = nil
	second, _, err := PrepareChart(client, configuration, options)
	require.NoError(t, err)
	require.Equal(t, ch, second)
	require.Nil(t, paths)
}

func TestPrepareChartOCIDependencies(t *testing.T) {
	client := chartClient(t)
	fixture := newRegistryFixture(t, false)
	configuration, err := client.ActionConfiguration()
	require.NoError(t, err)
	repository := "oci://" + strings.TrimPrefix(fixture.server.URL, "https://") + "/charts"
	path := dependencyChart(t, repository)
	ch, _, err := PrepareChart(client, configuration, ChartOptions{
		Chart: path, DependencyUpdate: new(true), RepositoryCAFile: &fixture.ca,
	})
	require.NoError(t, err)
	require.Equal(t, fixture.charts["1.0.0"].Metadata, ch.Dependencies()[0].Metadata)
	require.Equal(t, fixture.charts["1.0.0"].Templates, ch.Dependencies()[0].Templates)
}

func TestPrepareChartArchiveDependencyUpdateRejected(t *testing.T) {
	client := chartClient(t)
	configuration, err := client.ActionConfiguration()
	require.NoError(t, err)
	dir := dependencyChart(t, "file://../application")
	loaded, err := loader.Load(dir)
	require.NoError(t, err)
	archive, err := chartutil.Save(loaded, t.TempDir())
	require.NoError(t, err)
	ch, path, err := PrepareChart(client, configuration, ChartOptions{
		Chart: archive, DependencyUpdate: new(true),
	})
	require.ErrorContains(t, err, "directory")
	require.Nil(t, ch)
	require.Empty(t, path)
}

func TestPrepareChartDependencyReloadFailure(t *testing.T) {
	client := chartClient(t)
	original, archivePath, archive := chartArchive(t, "1.0.0")
	index := repo.NewIndexFile()
	require.NoError(t, index.MustAdd(original.Metadata, filepath.Base(archivePath), "", ""))
	indexData, err := yaml.Marshal(index)
	require.NoError(t, err)
	var chartPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.yaml" {
			_, _ = w.Write(indexData)
		} else {
			require.NoError(t, os.Remove(filepath.Join(chartPath, "Chart.yaml")))
			_, _ = w.Write(archive)
		}
	}))
	defer server.Close()
	chartPath = dependencyChart(t, server.URL)
	repositories := repo.NewFile()
	repositories.Update(&repo.Entry{Name: "dependencies", URL: server.URL})
	require.NoError(t, repositories.WriteFile(client.Settings.RepositoryConfig, 0600))
	configuration, err := client.ActionConfiguration()
	require.NoError(t, err)
	ch, path, err := PrepareChart(client, configuration, ChartOptions{
		Chart: chartPath, DependencyUpdate: new(true),
	})
	require.ErrorContains(t, err, "reload Helm chart")
	require.Nil(t, ch)
	require.Empty(t, path)
}
