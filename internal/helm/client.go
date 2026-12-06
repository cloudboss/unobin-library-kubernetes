package helm

import (
	"errors"
	"fmt"
	"math"
	"os"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/registry"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/tools/clientcmd"

	config "github.com/cloudboss/unobin-library-kubernetes/config/helm"
	kubernetes "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	"github.com/cloudboss/unobin-library-kubernetes/internal/client"
)

type Client struct {
	Settings  *cli.EnvSettings
	Namespace string
	Driver    string
	Getter    genericclioptions.RESTClientGetter
}

func NewClient(c *config.Configuration, namespace string) (*Client, error) {
	if c == nil {
		c = &config.Configuration{}
	}
	settings := cli.New()
	set(&settings.RegistryConfig, c.RegistryConfigPath)
	set(&settings.RepositoryConfig, c.RepositoryConfigPath)
	set(&settings.RepositoryCache, c.RepositoryCache)
	if c.BurstLimit != nil {
		if *c.BurstLimit < 0 || *c.BurstLimit > math.MaxInt32 {
			return nil, fmt.Errorf("burst-limit must be between 0 and 2147483647")
		}
		settings.BurstLimit = int(*c.BurstLimit)
	}
	if c.QPS != nil {
		if !validQPS(*c.QPS) {
			return nil, fmt.Errorf("qps must be finite, nonnegative, and fit float32")
		}
		settings.QPS = float32(*c.QPS)
	}
	if settings.BurstLimit < 0 || settings.BurstLimit > math.MaxInt32 {
		return nil, fmt.Errorf("burst-limit must be between 0 and 2147483647")
	}
	if !validQPS(float64(settings.QPS)) {
		return nil, fmt.Errorf("qps must be finite, nonnegative, and fit float32")
	}
	driver := os.Getenv("HELM_DRIVER")
	set(&driver, c.HelmDriver)
	if driver == "" {
		driver = "secret"
	}
	if driver != "secret" && driver != "configmap" {
		return nil, fmt.Errorf("helm-driver must be secret or configmap")
	}
	kube := kubernetes.Configuration{}
	if c.Kubernetes != nil {
		kube = *c.Kubernetes
	}
	resolvedNS := os.Getenv("HELM_NAMESPACE")
	set(&resolvedNS, c.Namespace)
	if namespace != "" {
		resolvedNS = namespace
	}
	if resolvedNS == "" && kube.Namespace != nil && *kube.Namespace != "" {
		resolvedNS = *kube.Namespace
	}
	if resolvedNS == "" {
		var err error
		resolvedNS, err = client.Namespace(&kube)
		if err != nil {
			if !errors.Is(err, clientcmd.ErrEmptyConfig) {
				return nil, err
			}
			resolvedNS = "default"
		}
	}
	kube.Namespace = &resolvedNS
	settings.SetNamespace(resolvedNS)
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	set(&rules.ExplicitPath, kube.Kubeconfig)
	getter := &restClientGetter{
		kubernetes: kube, namespace: resolvedNS, burst: settings.BurstLimit, qps: settings.QPS,
		access: rules,
	}
	return &Client{Settings: settings, Namespace: resolvedNS, Driver: driver, Getter: getter}, nil
}

func (c *Client) ActionConfiguration() (*action.Configuration, error) {
	registryClient, err := registry.NewClient(
		registry.ClientOptCredentialsFile(c.Settings.RegistryConfig))
	if err != nil {
		return nil, fmt.Errorf("create Helm registry client: %w", err)
	}
	result := &action.Configuration{RegistryClient: registryClient}
	if err := result.Init(c.Getter, c.Namespace, c.Driver, func(string, ...any) {}); err != nil {
		return nil, fmt.Errorf("initialize Helm actions: %w", err)
	}
	return result, nil
}

func validQPS(value float64) bool {
	return value >= 0 && value <= math.MaxFloat32 && !math.IsNaN(value)
}

func set[T any](dst *T, src *T) {
	if src != nil {
		*dst = *src
	}
}
