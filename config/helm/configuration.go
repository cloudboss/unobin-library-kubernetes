package helm

import (
	"github.com/cloudboss/unobin/pkg/runtime"
	"github.com/cloudboss/unobin/pkg/sdk/cfg"

	kubernetes "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
)

type Configuration struct {
	Kubernetes           *kubernetes.Configuration
	HelmDriver           *string
	Namespace            *string
	RegistryConfigPath   *string
	RepositoryConfigPath *string
	RepositoryCache      *string
	BurstLimit           *int64
	QPS                  *float64
}

func Library() *runtime.Library {
	return &runtime.Library{
		Name:        "helm-config",
		Description: "Helm configuration for Unobin.",
		Compatibility: runtime.LibraryCompatibility{
			RequiredAPI: "1.2", SuggestedUnobinVersion: "v0.15.0-a.1",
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
