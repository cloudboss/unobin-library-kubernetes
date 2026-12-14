package helm

import (
	"github.com/cloudboss/unobin/pkg/runtime"
	"github.com/cloudboss/unobin/pkg/sdk/cfg"

	kubernetes "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
)

// Configuration defines Helm client settings and nested Kubernetes access.
type Configuration struct {
	// Kubernetes sets cluster connection and authentication options.
	Kubernetes *kubernetes.Configuration
	// HelmDriver sets the release storage backend: secret or configmap.
	HelmDriver *string
	// Namespace sets the default Helm release namespace.
	Namespace *string
	// RegistryConfigPath sets the OCI registry credentials file path.
	RegistryConfigPath *string
	// RepositoryConfigPath sets the Helm repositories configuration file path.
	RepositoryConfigPath *string
	// RepositoryCache sets the Helm repository index and chart cache directory.
	RepositoryCache *string
	// BurstLimit sets the client-go burst limit for Kubernetes API requests.
	BurstLimit *int64
	// QPS sets the client-go query rate limit for Kubernetes API requests.
	QPS *float64
}

func Library() *runtime.Library {
	return &runtime.Library{
		Name:        "helm-config",
		Description: "Helm configuration for Unobin.",
		Compatibility: runtime.LibraryCompatibility{
			RequiredAPI: "1.2", SuggestedUnobinVersion: "v0.15.0-a.11",
		},
		Configuration: LibraryConfiguration(),
	}
}

func LibraryConfiguration() *cfg.ConfigurationType[*Configuration] {
	return &cfg.ConfigurationType[*Configuration]{
		Description: "Helm client configuration",
		New:         func() *Configuration { return &Configuration{} },
	}
}
