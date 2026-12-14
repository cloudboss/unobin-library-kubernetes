package v1

import (
	"github.com/cloudboss/unobin/pkg/runtime"

	"github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	svc "github.com/cloudboss/unobin-library-kubernetes/internal/api/networking/v1"
)

func Library() *runtime.Library {
	return &runtime.Library{
		Name:        "kubernetes-networking-v1",
		Description: "Kubernetes networking/v1 objects for Unobin.",
		Compatibility: runtime.LibraryCompatibility{
			RequiredAPI:            "1.2",
			SuggestedUnobinVersion: "v0.15.0-a.11",
		},
		Configuration: kubernetes.LibraryConfiguration(),
		DataSources: map[string]runtime.DataSourceRegistration{
			"ingress-class": runtime.MakeDataSource[
				svc.IngressClassDataSource, *svc.IngressClassDataSourceOutput, *kubernetes.Configuration,
			](),
			"network-policy": runtime.MakeDataSource[
				svc.NetworkPolicyDataSource, *svc.NetworkPolicyDataSourceOutput, *kubernetes.Configuration,
			](),
			"ingress": runtime.MakeDataSource[
				svc.IngressDataSource, *svc.IngressDataSourceOutput, *kubernetes.Configuration,
			](),
		},
		Resources: map[string]runtime.ResourceRegistration{
			"network-policy": runtime.MakeResource[
				svc.NetworkPolicyResource, *svc.NetworkPolicyResourceOutput, *kubernetes.Configuration,
			]((&svc.NetworkPolicyResource{}).ResourceDefinition()),
			"ingress": runtime.MakeResource[
				svc.IngressResource, *svc.IngressResourceOutput, *kubernetes.Configuration,
			]((&svc.IngressResource{}).ResourceDefinition()),
			"ingress-class": runtime.MakeResource[
				svc.IngressClassResource, *svc.IngressClassResourceOutput, *kubernetes.Configuration,
			]((&svc.IngressClassResource{}).ResourceDefinition()),
		},
	}
}
