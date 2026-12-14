package helm

import (
	"github.com/cloudboss/unobin/pkg/runtime"

	config "github.com/cloudboss/unobin-library-kubernetes/config/helm"
	internal "github.com/cloudboss/unobin-library-kubernetes/internal/helm"
)

func Library() *runtime.Library {
	return &runtime.Library{
		Name:        "helm",
		Description: "Helm for Unobin.",
		Compatibility: runtime.LibraryCompatibility{
			RequiredAPI: "1.2", SuggestedUnobinVersion: "v0.15.0-a.11",
		},
		Configuration: config.LibraryConfiguration(),
		Resources: map[string]runtime.ResourceRegistration{
			"release": runtime.MakeResource[
				internal.ReleaseResource, *internal.ReleaseResourceOutput, *config.Configuration,
			]((&internal.ReleaseResource{}).ResourceDefinition()),
		},
		DataSources: map[string]runtime.DataSourceRegistration{
			"template": runtime.MakeDataSource[
				internal.TemplateDataSource, *internal.TemplateDataSourceOutput, *config.Configuration,
			](),
		},
	}
}
