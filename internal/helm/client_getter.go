package helm

import (
	"fmt"
	"net/http"
	"slices"
	"sync"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	kubernetes "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	"github.com/cloudboss/unobin-library-kubernetes/internal/client"
)

type restClientGetter struct {
	kubernetes kubernetes.Configuration
	namespace  string
	burst      int
	qps        float32
	access     clientcmd.ConfigAccess

	mu         sync.Mutex
	restConfig *rest.Config
	discovery  discovery.CachedDiscoveryInterface
	mapper     meta.RESTMapper
}

func (c *restClientGetter) restConfigLocked() (*rest.Config, error) {
	if c.restConfig == nil {
		resolved, err := client.Load(&c.kubernetes)
		if err != nil {
			return nil, err
		}
		resolved.Burst, resolved.QPS = c.burst, c.qps
		c.restConfig = resolved
	}
	return cloneRESTConfig(c.restConfig), nil
}

func cloneRESTConfig(src *rest.Config) *rest.Config {
	copied := rest.CopyConfig(src)
	copied.Impersonate.Groups = slices.Clone(src.Impersonate.Groups)
	if src.Impersonate.Extra != nil {
		extra := make(map[string][]string, len(src.Impersonate.Extra))
		for key, values := range src.Impersonate.Extra {
			extra[key] = slices.Clone(values)
		}
		copied.Impersonate.Extra = extra
	}
	return copied
}

func (c *restClientGetter) discoveryLocked() (discovery.CachedDiscoveryInterface, error) {
	if c.discovery != nil {
		return c.discovery, nil
	}
	resolved, err := c.restConfigLocked()
	if err != nil {
		return nil, err
	}
	api, err := discovery.NewDiscoveryClientForConfig(resolved)
	if err != nil {
		return nil, fmt.Errorf("create Helm discovery client: %w", err)
	}
	c.discovery = memory.NewMemCacheClient(api)
	return c.discovery, nil
}

func (c *restClientGetter) ToRESTConfig() (*rest.Config, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.restConfigLocked()
}

func (c *restClientGetter) ToDiscoveryClient() (discovery.CachedDiscoveryInterface, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.discoveryLocked()
}

func (c *restClientGetter) ToRESTMapper() (meta.RESTMapper, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.mapper != nil {
		return c.mapper, nil
	}
	cached, err := c.discoveryLocked()
	if err != nil {
		return nil, err
	}
	c.mapper = restmapper.NewDeferredDiscoveryRESTMapper(cached)
	return c.mapper, nil
}

func (c *restClientGetter) ToRawKubeConfigLoader() clientcmd.ClientConfig {
	return c
}

func (c *restClientGetter) ClientConfig() (*rest.Config, error) {
	return c.ToRESTConfig()
}

func (c *restClientGetter) Namespace() (string, bool, error) {
	return c.namespace, true, nil
}

func (c *restClientGetter) ConfigAccess() clientcmd.ConfigAccess {
	return c.access
}

func (c *restClientGetter) RawConfig() (clientcmdapi.Config, error) {
	resolved, err := c.ToRESTConfig()
	if err != nil {
		return clientcmdapi.Config{}, err
	}
	cluster := &clientcmdapi.Cluster{
		Server: resolved.Host, TLSServerName: resolved.ServerName,
		InsecureSkipTLSVerify: resolved.Insecure, CertificateAuthority: resolved.CAFile,
		CertificateAuthorityData: resolved.CAData, DisableCompression: resolved.DisableCompression,
	}
	if resolved.Proxy != nil {
		request, err := http.NewRequest(http.MethodGet, resolved.Host, nil)
		if err != nil {
			return clientcmdapi.Config{}, fmt.Errorf("create Helm proxy request: %w", err)
		}
		proxy, err := resolved.Proxy(request)
		if err != nil {
			return clientcmdapi.Config{}, fmt.Errorf("resolve Helm proxy: %w", err)
		}
		if proxy != nil {
			cluster.ProxyURL = proxy.String()
		}
	}
	// Derive the raw configuration from the resolved client so every method targets the same cluster.
	return clientcmdapi.Config{
		CurrentContext: "helm",
		Clusters:       map[string]*clientcmdapi.Cluster{"helm": cluster},
		Contexts: map[string]*clientcmdapi.Context{"helm": {
			Cluster: "helm", AuthInfo: "helm", Namespace: c.namespace,
		}},
		AuthInfos: map[string]*clientcmdapi.AuthInfo{"helm": {
			ClientCertificate: resolved.CertFile, ClientCertificateData: resolved.CertData,
			ClientKey: resolved.KeyFile, ClientKeyData: resolved.KeyData,
			Token: resolved.BearerToken, TokenFile: resolved.BearerTokenFile,
			Username: resolved.Username, Password: resolved.Password,
			Impersonate: resolved.Impersonate.UserName, ImpersonateUID: resolved.Impersonate.UID,
			ImpersonateGroups:    resolved.Impersonate.Groups,
			ImpersonateUserExtra: resolved.Impersonate.Extra,
			AuthProvider:         resolved.AuthProvider, Exec: resolved.ExecProvider,
		}},
	}, nil
}
