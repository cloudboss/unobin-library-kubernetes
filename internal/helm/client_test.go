package helm

import (
	"encoding/base64"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/tools/clientcmd"

	config "github.com/cloudboss/unobin-library-kubernetes/config/helm"
	kubernetes "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
)

func helmEnvironment(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"HELM_DRIVER", "HELM_NAMESPACE", "HELM_DEBUG", "HELM_BURST_LIMIT", "HELM_QPS",
		"HELM_PLUGINS", "HELM_REGISTRY_CONFIG", "HELM_REPOSITORY_CONFIG", "HELM_REPOSITORY_CACHE",
	} {
		t.Setenv(key, "")
		require.NoError(t, os.Unsetenv(key))
	}
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "missing"))
}

func clusterConfiguration(t *testing.T) *kubernetes.Configuration {
	t.Helper()
	path, err := filepath.Abs("../client/testdata/contexts.yaml")
	require.NoError(t, err)
	return &kubernetes.Configuration{Kubeconfig: &path}
}

func TestClientDefaultsAndEnvironment(t *testing.T) {
	helmEnvironment(t)
	defaults, err := NewClient(nil, "")
	require.NoError(t, err)
	require.Equal(t, 100, defaults.Settings.BurstLimit)
	require.Zero(t, defaults.Settings.QPS)
	require.False(t, defaults.Settings.Debug)
	require.NotEmpty(t, defaults.Settings.RepositoryConfig)
	require.NotEmpty(t, defaults.Settings.RegistryConfig)
	for _, key := range []string{
		"HELM_PLUGINS", "HELM_REGISTRY_CONFIG", "HELM_REPOSITORY_CONFIG", "HELM_REPOSITORY_CACHE",
	} {
		t.Setenv(key, filepath.Join(t.TempDir(), key))
	}
	t.Setenv("HELM_DEBUG", "true")
	t.Setenv("HELM_BURST_LIMIT", "123")
	t.Setenv("HELM_QPS", "12.5")
	c, err := NewClient(nil, "")
	require.NoError(t, err)
	require.Equal(t, "secret", c.Driver)
	require.Equal(t, "default", c.Namespace)
	require.True(t, c.Settings.Debug)
	require.Equal(t, 123, c.Settings.BurstLimit)
	require.Equal(t, float32(12.5), c.Settings.QPS)
	for _, field := range []struct{ got, key string }{
		{c.Settings.PluginsDirectory, "HELM_PLUGINS"},
		{c.Settings.RegistryConfig, "HELM_REGISTRY_CONFIG"},
		{c.Settings.RepositoryConfig, "HELM_REPOSITORY_CONFIG"},
		{c.Settings.RepositoryCache, "HELM_REPOSITORY_CACHE"},
	} {
		require.Equal(t, os.Getenv(field.key), field.got)
	}
	t.Setenv("HELM_DRIVER", "configmap")
	c, err = NewClient(nil, "")
	require.NoError(t, err)
	require.Equal(t, "configmap", c.Driver)
}

func TestExplicitSettingsOverrideEnvironment(t *testing.T) {
	helmEnvironment(t)
	t.Setenv("HELM_DRIVER", "memory")
	t.Setenv("HELM_BURST_LIMIT", "123")
	t.Setenv("HELM_QPS", "12.5")
	c, err := NewClient(&config.Configuration{
		HelmDriver: new("configmap"), BurstLimit: new(int64(0)), QPS: new(float64(0)),
		RegistryConfigPath: new("/registry.json"), RepositoryConfigPath: new("/repos.yaml"),
		RepositoryCache: new("/cache"),
	}, "")
	require.NoError(t, err)
	require.Equal(t, "configmap", c.Driver)
	require.Zero(t, c.Settings.BurstLimit)
	require.Zero(t, c.Settings.QPS)
	require.Equal(t, "/registry.json", c.Settings.RegistryConfig)
	require.Equal(t, "/repos.yaml", c.Settings.RepositoryConfig)
	require.Equal(t, "/cache", c.Settings.RepositoryCache)
}

func TestNamespacePrecedenceAndAliasIsolation(t *testing.T) {
	helmEnvironment(t)
	t.Setenv("HELM_NAMESPACE", "environment")
	base := &config.Configuration{Kubernetes: clusterConfiguration(t)}
	base.Kubernetes.Namespace = new("kubernetes")
	for _, tt := range []struct {
		name, operation, want string
		namespace             *string
	}{
		{name: "environment", want: "environment"},
		{name: "configuration", namespace: new("configured"), want: "configured"},
		{name: "operation", namespace: new("configured"), operation: "operation", want: "operation"},
		{name: "empty configuration", namespace: new(""), want: "kubernetes"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			alias := *base
			alias.Namespace = tt.namespace
			c, err := NewClient(&alias, tt.operation)
			require.NoError(t, err)
			require.Equal(t, tt.want, c.Namespace)
			ns, _, err := c.Getter.ToRawKubeConfigLoader().Namespace()
			require.NoError(t, err)
			require.Equal(t, tt.want, ns)
			require.Equal(t, tt.want, c.Settings.Namespace())
			require.Equal(t, "kubernetes", *base.Kubernetes.Namespace)
		})
	}
	t.Setenv("HELM_NAMESPACE", "")
	c, err := NewClient(base, "")
	require.NoError(t, err)
	require.Equal(t, "kubernetes", c.Namespace)
	other, err := NewClient(base, "other")
	require.NoError(t, err)
	other.Settings.RepositoryCache = "/changed"
	require.NotEqual(t, other.Settings.RepositoryCache, c.Settings.RepositoryCache)
	require.Equal(t, "kubernetes", c.Namespace)
}

func TestRejectStorageDriversAndClientLimits(t *testing.T) {
	helmEnvironment(t)
	for _, driver := range []string{"memory", "sql", "secrets", "unknown-secret-value"} {
		t.Setenv("HELM_DRIVER", driver)
		_, err := NewClient(nil, "")
		require.ErrorContains(t, err, "helm-driver")
		require.NotContains(t, err.Error(), driver)
	}
	t.Setenv("HELM_DRIVER", "")
	for _, c := range []*config.Configuration{
		{BurstLimit: new(int64(-1))}, {BurstLimit: new(int64(math.MaxInt32) + 1)},
		{QPS: new(-1.0)}, {QPS: new(math.NaN())}, {QPS: new(math.Inf(1))},
		{QPS: new(float64(math.MaxFloat32) * 2)},
	} {
		_, err := NewClient(c, "")
		require.Error(t, err)
	}
	t.Setenv("HELM_BURST_LIMIT", "-1")
	_, err := NewClient(nil, "")
	require.ErrorContains(t, err, "burst-limit")
	t.Setenv("HELM_BURST_LIMIT", "100")
	t.Setenv("HELM_QPS", "-1")
	_, err = NewClient(nil, "")
	require.ErrorContains(t, err, "qps")
}

func TestClientGetterUsesSharedAuthentication(t *testing.T) {
	helmEnvironment(t)
	t.Setenv("HELM_KUBETOKEN", "ignored-token")
	t.Setenv("HELM_KUBEAPISERVER", "https://ignored.example")
	t.Setenv("HELM_KUBECONTEXT", "missing")
	t.Setenv("HELM_KUBEASUSER", "ignored-user")
	kube := clusterConfiguration(t)
	kube.CurrentContext, kube.Token = new("prod"), new("explicit-token")
	kube.As, kube.AsGroups = new("user"), &[]string{"group"}
	kube.DisableCompression = new(false)
	kube.ProxyURL = new("http://proxy.example")
	kube.ClientCertificateData = new(base64.StdEncoding.EncodeToString([]byte("certificate")))
	kube.ClientKeyData = new(base64.StdEncoding.EncodeToString([]byte("key")))
	c, err := NewClient(&config.Configuration{
		Kubernetes: kube, BurstLimit: new(int64(42)), QPS: new(7.5),
	}, "operation")
	require.NoError(t, err)
	resolved, err := c.Getter.ToRESTConfig()
	require.NoError(t, err)
	require.Equal(t, "https://prod.example", resolved.Host)
	require.Equal(t, "explicit-token", resolved.BearerToken)
	require.Equal(t, []byte("certificate"), resolved.CertData)
	require.Equal(t, []byte("key"), resolved.KeyData)
	require.Equal(t, "user", resolved.Impersonate.UserName)
	require.Equal(t, []string{"group"}, resolved.Impersonate.Groups)
	require.Equal(t, 42, resolved.Burst)
	require.Equal(t, float32(7.5), resolved.QPS)
	resolved.Impersonate.Groups[0] = "changed"
	second, err := c.Getter.ToRawKubeConfigLoader().ClientConfig()
	require.NoError(t, err)
	require.Equal(t, []string{"group"}, second.Impersonate.Groups)
	raw, err := c.Getter.ToRawKubeConfigLoader().RawConfig()
	require.NoError(t, err)
	selected := raw.Contexts[raw.CurrentContext]
	require.Equal(t, "operation", selected.Namespace)
	require.Equal(t, "https://prod.example", raw.Clusters[selected.Cluster].Server)
	require.Equal(t, "explicit-token", raw.AuthInfos[selected.AuthInfo].Token)
	require.Equal(t, "http://proxy.example", raw.Clusters[selected.Cluster].ProxyURL)
	fromRaw, err := clientcmd.NewDefaultClientConfig(raw, &clientcmd.ConfigOverrides{}).ClientConfig()
	require.NoError(t, err)
	require.Equal(t, second.Host, fromRaw.Host)
	require.Equal(t, second.BearerToken, fromRaw.BearerToken)
}

func TestDiscoveryAndMapperUseSelectedCluster(t *testing.T) {
	helmEnvironment(t)
	var paths []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer selected-token", r.Header.Get("Authorization"))
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api":
			_ = json.NewEncoder(w).Encode(metav1.APIVersions{Versions: []string{"v1"}})
		case "/apis":
			_ = json.NewEncoder(w).Encode(metav1.APIGroupList{})
		case "/api/v1":
			_ = json.NewEncoder(w).Encode(metav1.APIResourceList{
				GroupVersion: "v1", APIResources: []metav1.APIResource{
					{Name: "configmaps", Kind: "ConfigMap", Namespaced: true},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c, err := NewClient(&config.Configuration{Kubernetes: &kubernetes.Configuration{
		Server: new(server.URL), Token: new("selected-token"), InsecureSkipTLSVerify: new(true),
	}}, "selected")
	require.NoError(t, err)
	discovery, err := c.Getter.ToDiscoveryClient()
	require.NoError(t, err)
	resources, err := discovery.ServerResourcesForGroupVersion("v1")
	require.NoError(t, err)
	require.Equal(t, []metav1.APIResource{
		{Name: "configmaps", Kind: "ConfigMap", Namespaced: true},
	}, resources.APIResources)
	mapper, err := c.Getter.ToRESTMapper()
	require.NoError(t, err)
	mapping, err := mapper.RESTMapping(schema.GroupKind{Kind: "ConfigMap"}, "v1")
	require.NoError(t, err)
	require.Equal(t, "configmaps", mapping.Resource.Resource)
	require.Contains(t, paths, "/api/v1")
}

func TestRawGetterPreservesExecAuthenticationAndTLSOverrides(t *testing.T) {
	helmEnvironment(t)
	kube := clusterConfiguration(t)
	kube.InsecureSkipTLSVerify = new(false)
	kube.TLSServerName = new("api.example")
	kube.Exec = &kubernetes.Exec{
		Command: "credential-helper", APIVersion: "client.authentication.k8s.io/v1",
		InteractiveMode: new("Never"), Args: &[]string{"--cluster", "selected"},
		Env: &[]kubernetes.ExecEnv{{Name: "AUTH", Value: "private-exec-value"}},
	}
	c, err := NewClient(&config.Configuration{Kubernetes: kube}, "selected")
	require.NoError(t, err)
	resolved, err := c.Getter.ToRESTConfig()
	require.NoError(t, err)
	require.Empty(t, resolved.BearerToken)
	require.False(t, resolved.Insecure)
	raw, err := c.Getter.ToRawKubeConfigLoader().RawConfig()
	require.NoError(t, err)
	context := raw.Contexts[raw.CurrentContext]
	auth := raw.AuthInfos[context.AuthInfo]
	require.Empty(t, auth.Token)
	require.Equal(t, resolved.ExecProvider, auth.Exec)
	require.Equal(t, "credential-helper", auth.Exec.Command)
	require.Equal(t, "private-exec-value", auth.Exec.Env[0].Value)
	require.False(t, raw.Clusters[context.Cluster].InsecureSkipTLSVerify)
	require.Equal(t, "api.example", raw.Clusters[context.Cluster].TLSServerName)
	fromRaw, err := clientcmd.NewDefaultClientConfig(raw, &clientcmd.ConfigOverrides{}).ClientConfig()
	require.NoError(t, err)
	require.Equal(t, resolved.ExecProvider, fromRaw.ExecProvider)
}

func TestActionConfigurationIsPerOperation(t *testing.T) {
	helmEnvironment(t)
	for _, driver := range []string{"secret", "configmap"} {
		c, err := NewClient(&config.Configuration{HelmDriver: &driver}, "selected")
		require.NoError(t, err)
		first, err := c.ActionConfiguration()
		require.NoError(t, err)
		second, err := c.ActionConfiguration()
		require.NoError(t, err)
		require.NotSame(t, first, second)
		require.NotSame(t, first.Releases, second.Releases)
		require.NotSame(t, first.RegistryClient, second.RegistryClient)
		require.NotNil(t, first.RegistryClient)
		require.Same(t, c.Getter, first.RESTClientGetter)
		if driver == "secret" {
			require.Equal(t, "Secret", first.Releases.Name())
		} else {
			require.Equal(t, "ConfigMap", first.Releases.Name())
		}
	}
}

func TestClientConfigurationErrors(t *testing.T) {
	helmEnvironment(t)
	c, err := NewClient(&config.Configuration{Kubernetes: &kubernetes.Configuration{
		Server: new("https://cluster.example"), ClientKeyData: new("private-invalid-base64"),
	}}, "")
	require.Error(t, err)
	require.Nil(t, c)
	require.NotContains(t, err.Error(), "private-invalid-base64")
	_, err = NewClient(&config.Configuration{Kubernetes: &kubernetes.Configuration{
		Kubeconfig: new(filepath.Join(t.TempDir(), "missing")),
	}}, "")
	require.Error(t, err)

	c, err = NewClient(nil, "")
	require.NoError(t, err)
	_, err = c.Getter.ToRESTConfig()
	require.Error(t, err)
	_, err = c.Getter.ToDiscoveryClient()
	require.Error(t, err)
	_, err = c.Getter.ToRESTMapper()
	require.Error(t, err)
	_, err = c.Getter.ToRawKubeConfigLoader().RawConfig()
	require.Error(t, err)
}

func TestRestClientGetterMemoizesDiscoveryAndMapper(t *testing.T) {
	helmEnvironment(t)
	var discoveryCalls int
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		discoveryCalls++
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api":
			_ = json.NewEncoder(w).Encode(metav1.APIVersions{Versions: []string{"v1"}})
		case "/apis":
			_ = json.NewEncoder(w).Encode(metav1.APIGroupList{})
		case "/api/v1":
			_ = json.NewEncoder(w).Encode(metav1.APIResourceList{
				GroupVersion: "v1", APIResources: []metav1.APIResource{
					{Name: "configmaps", Kind: "ConfigMap", Namespaced: true},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c, err := NewClient(&config.Configuration{Kubernetes: &kubernetes.Configuration{
		Server: new(server.URL), InsecureSkipTLSVerify: new(true),
	}}, "app")
	require.NoError(t, err)
	firstDiscovery, err := c.Getter.ToDiscoveryClient()
	require.NoError(t, err)
	secondDiscovery, err := c.Getter.ToDiscoveryClient()
	require.NoError(t, err)
	require.Same(t, firstDiscovery, secondDiscovery)
	firstMapper, err := c.Getter.ToRESTMapper()
	require.NoError(t, err)
	secondMapper, err := c.Getter.ToRESTMapper()
	require.NoError(t, err)
	require.Same(t, firstMapper, secondMapper)
	_, err = firstMapper.RESTMapping(schema.GroupKind{Kind: "ConfigMap"}, "v1")
	require.NoError(t, err)
	afterFirst := discoveryCalls
	_, err = secondMapper.RESTMapping(schema.GroupKind{Kind: "ConfigMap"}, "v1")
	require.NoError(t, err)
	require.Equal(t, afterFirst, discoveryCalls)
}

func TestNewClientSkipsKubeconfigWhenNamespaceExplicit(t *testing.T) {
	helmEnvironment(t)
	badConfig := filepath.Join(t.TempDir(), "broken.yaml")
	require.NoError(t, os.WriteFile(badConfig, []byte("apiVersion: [\n"), 0600))
	t.Setenv("KUBECONFIG", badConfig)
	c, err := NewClient(nil, "app")
	require.NoError(t, err)
	require.Equal(t, "app", c.Namespace)
}
