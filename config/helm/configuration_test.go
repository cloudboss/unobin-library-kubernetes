package helm_test

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/cloudboss/unobin/pkg/goschema"
	"github.com/cloudboss/unobin/pkg/sdk/cfg"
	"github.com/stretchr/testify/require"

	config "github.com/cloudboss/unobin-library-kubernetes/config/helm"
	"github.com/cloudboss/unobin-library-kubernetes/internal/testutil"
)

func TestLibraryConfiguration(t *testing.T) {
	lib := config.Library()
	require.Equal(t, "helm-config", lib.Name)
	require.Empty(t, lib.Resources)
	require.Empty(t, lib.DataSources)
	require.Empty(t, lib.Actions)
	require.Equal(t, reflect.TypeFor[*config.Configuration](), lib.Configuration.ValueType())
	require.NoError(t, cfg.ValidateConfigurationType(lib.Configuration))
	first := config.LibraryConfiguration().NewAny().(*config.Configuration)
	first.HelmDriver = new("configmap")
	second := config.LibraryConfiguration().NewAny().(*config.Configuration)
	require.Nil(t, second.HelmDriver)
	require.Nil(t, second.Kubernetes)
}

func TestConfigurationSchema(t *testing.T) {
	root := testutil.LibraryModuleRoot(t)
	schema, warnings, err := goschema.ReadLibraryConfiguration(
		filepath.Join(root.Dir, "config", "helm"), root, testutil.UnobinModuleRoot(t))
	require.NoError(t, err)
	require.Empty(t, warnings)
	view, err := cfg.View(config.LibraryConfiguration())
	require.NoError(t, err)
	require.Equal(t, view.Identity, schema.ConfigurationIdentity)
	require.Equal(t, view.SchemaDigest, schema.ConfigurationDigest)
	require.Equal(t, []string{
		"kubernetes.client-key-data", "kubernetes.exec.env.*.value", "kubernetes.token",
	}, view.NonpersistentPaths)
	require.Equal(t, view.NonpersistentPaths, schema.ConfigurationNonpersistentPaths)
	var names []string
	for _, field := range cfg.Describe(config.LibraryConfiguration()) {
		names = append(names, field.Name)
		require.True(t, field.Optional, field.Name)
		if field.Name == "kubernetes" {
			for _, nested := range field.Fields {
				if nested.Name == "token" || nested.Name == "client-key-data" {
					require.True(t, nested.AllowNonpersistent, nested.Name)
				}
			}
		}
	}
	require.Equal(t, []string{
		"kubernetes", "helm-driver", "namespace", "debug", "plugins-path",
		"registry-config-path", "repository-config-path", "repository-cache", "burst-limit", "qps",
	}, names)
}

func TestDecodeConfiguration(t *testing.T) {
	decoded, err := cfg.Decode(config.LibraryConfiguration(), map[string]any{
		"kubernetes": map[string]any{
			"server": "https://cluster.example", "token": "private-token",
			"client-key-data": "a2V5",
			"exec": map[string]any{
				"command": "helper", "api-version": "client.authentication.k8s.io/v1",
				"env": []any{map[string]any{"name": "SECRET", "value": "private-env"}},
			},
		},
		"helm-driver": "configmap", "namespace": "helm-ns", "debug": false,
		"plugins-path": "/plugins", "registry-config-path": "/registry.json",
		"repository-config-path": "/repositories.yaml", "repository-cache": "/cache",
		"burst-limit": 0, "qps": 0.0,
	})
	require.NoError(t, err)
	got := decoded.(*config.Configuration)
	require.Equal(t, "https://cluster.example", *got.Kubernetes.Server)
	require.Equal(t, "private-token", *got.Kubernetes.Token)
	require.Equal(t, "a2V5", *got.Kubernetes.ClientKeyData)
	require.Equal(t, "private-env", (*got.Kubernetes.Exec.Env)[0].Value)
	require.Equal(t, "configmap", *got.HelmDriver)
	require.Equal(t, "helm-ns", *got.Namespace)
	require.Equal(t, new(false), got.Debug)
	require.Equal(t, new(int64(0)), got.BurstLimit)
	require.Equal(t, new(float64(0)), got.QPS)
	require.Equal(t, "/plugins", *got.PluginsPath)
	require.Equal(t, "/registry.json", *got.RegistryConfigPath)
	require.Equal(t, "/repositories.yaml", *got.RepositoryConfigPath)
	require.Equal(t, "/cache", *got.RepositoryCache)

	empty, err := cfg.Decode(config.LibraryConfiguration(), map[string]any{})
	require.NoError(t, err)
	require.Equal(t, &config.Configuration{}, empty)
}

func TestRejectInvalidConfigurationFields(t *testing.T) {
	for _, body := range []map[string]any{
		{"helmDriver": "secret"},
		{"repositoryConfigPath": "path"},
		{"kubernetes": map[string]any{"currentContext": "ctx"}},
		{"kubernetes": "cluster"},
		{"debug": "yes"},
		{"registries": []any{}},
		{"experiments": map[string]any{"manifest": true}},
	} {
		_, err := cfg.Decode(config.LibraryConfiguration(), body)
		require.Error(t, err)
	}
}
