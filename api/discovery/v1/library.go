package v1

import (
	"github.com/cloudboss/unobin/pkg/runtime"

	"github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	discovery "github.com/cloudboss/unobin-library-kubernetes/internal/api/discovery/v1"
)

func Library() *runtime.Library {
	return &runtime.Library{
		Name:        "kubernetes-discovery-v1",
		Description: "Kubernetes discovery/v1 objects for Unobin.",
		Compatibility: runtime.LibraryCompatibility{
			RequiredAPI:            "1.2",
			SuggestedUnobinVersion: "v0.15.0-a.11",
		},
		Configuration: kubernetes.LibraryConfiguration(),
		DataSources: map[string]runtime.DataSourceRegistration{
			"endpoint-slice": runtime.MakeDataSource[
				discovery.EndpointSliceDataSource,
				*discovery.EndpointSliceDataSourceOutput,
				*kubernetes.Configuration,
			](),
		},
		Resources: map[string]runtime.ResourceRegistration{
			"endpoint-slice": runtime.MakeResource[
				discovery.EndpointSliceResource,
				*discovery.EndpointSliceResourceOutput,
				*kubernetes.Configuration,
			]((&discovery.EndpointSliceResource{}).ResourceDefinition()),
		},
	}
}
