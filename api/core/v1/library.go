package v1

import (
	"github.com/cloudboss/unobin/pkg/runtime"

	"github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	svc "github.com/cloudboss/unobin-library-kubernetes/internal/api/core/v1"
)

func Library() *runtime.Library {
	pv := runtime.MakeResource[
		svc.PersistentVolumeResource, *svc.PersistentVolumeResourceOutput, *kubernetes.Configuration,
	]((&svc.PersistentVolumeResource{}).ResourceDefinition())
	pvc := runtime.MakeResource[
		svc.PersistentVolumeClaimResource, *svc.PersistentVolumeClaimResourceOutput,
		*kubernetes.Configuration,
	]((&svc.PersistentVolumeClaimResource{}).ResourceDefinition())
	pod := runtime.MakeResource[
		svc.PodResource, *svc.PodResourceOutput, *kubernetes.Configuration,
	]((&svc.PodResource{}).ResourceDefinition())
	rc := runtime.MakeResource[
		svc.ReplicationControllerResource, *svc.ReplicationControllerResourceOutput,
		*kubernetes.Configuration,
	]((&svc.ReplicationControllerResource{}).ResourceDefinition())
	return &runtime.Library{
		Name:        "kubernetes-core-v1",
		Description: "Kubernetes core/v1 objects for Unobin.",
		Compatibility: runtime.LibraryCompatibility{
			RequiredAPI:            "1.2",
			SuggestedUnobinVersion: "v0.15.0-a.11",
		},
		Configuration: kubernetes.LibraryConfiguration(),
		Actions: map[string]runtime.ActionRegistration{
			"drain-node": runtime.MakeAction[
				svc.DrainNodeAction, *svc.DrainNodeActionOutput, *kubernetes.Configuration,
			](),
			"cordon-node": runtime.MakeAction[
				svc.CordonNodeAction, *svc.CordonNodeActionOutput, *kubernetes.Configuration,
			](),
			"uncordon-node": runtime.MakeAction[
				svc.UncordonNodeAction, *svc.UncordonNodeActionOutput, *kubernetes.Configuration,
			](),
		},
		DataSources: map[string]runtime.DataSourceRegistration{
			"config-map": runtime.MakeDataSource[
				svc.ConfigMapDataSource, *svc.ConfigMapDataSourceOutput, *kubernetes.Configuration,
			](),
			"endpoints": runtime.MakeDataSource[
				svc.EndpointsDataSource, *svc.EndpointsDataSourceOutput, *kubernetes.Configuration,
			](),
			"namespace": runtime.MakeDataSource[
				svc.NamespaceDataSource, *svc.NamespaceDataSourceOutput, *kubernetes.Configuration,
			](),
			"namespaces": runtime.MakeDataSource[
				svc.NamespacesDataSource, *svc.NamespacesDataSourceOutput, *kubernetes.Configuration,
			](),
			"node": runtime.MakeDataSource[
				svc.NodeDataSource, *svc.NodeDataSourceOutput, *kubernetes.Configuration,
			](),
			"nodes": runtime.MakeDataSource[
				svc.NodesDataSource, *svc.NodesDataSourceOutput, *kubernetes.Configuration,
			](),
			"persistent-volume": runtime.MakeDataSource[
				svc.PersistentVolumeDataSource, *svc.PersistentVolumeDataSourceOutput,
				*kubernetes.Configuration,
			](),
			"persistent-volume-claim": runtime.MakeDataSource[
				svc.PersistentVolumeClaimDataSource, *svc.PersistentVolumeClaimDataSourceOutput,
				*kubernetes.Configuration,
			](),
			"pod": runtime.MakeDataSource[
				svc.PodDataSource, *svc.PodDataSourceOutput, *kubernetes.Configuration,
			](),
			"secret": runtime.MakeDataSource[
				svc.SecretDataSource, *svc.SecretDataSourceOutput, *kubernetes.Configuration,
			](),
			"server-version": runtime.MakeDataSource[
				svc.ServerVersionDataSource, *svc.ServerVersionDataSourceOutput,
				*kubernetes.Configuration,
			](),
			"service": runtime.MakeDataSource[
				svc.ServiceDataSource, *svc.ServiceDataSourceOutput, *kubernetes.Configuration,
			](),
			"service-account": runtime.MakeDataSource[
				svc.ServiceAccountDataSource, *svc.ServiceAccountDataSourceOutput,
				*kubernetes.Configuration,
			](),
		},
		Resources: map[string]runtime.ResourceRegistration{
			"config-map-data": runtime.MakeResource[
				svc.ConfigMapDataResource, *svc.ConfigMapDataResourceOutput, *kubernetes.Configuration,
			]((&svc.ConfigMapDataResource{}).ResourceDefinition()),
			"endpoints": runtime.MakeResource[
				svc.EndpointsResource, *svc.EndpointsResourceOutput, *kubernetes.Configuration,
			]((&svc.EndpointsResource{}).ResourceDefinition()),
			"limit-range": runtime.MakeResource[
				svc.LimitRangeResource, *svc.LimitRangeResourceOutput, *kubernetes.Configuration,
			]((&svc.LimitRangeResource{}).ResourceDefinition()),
			"node-taint": runtime.MakeResource[
				svc.NodeTaintResource, *svc.NodeTaintResourceOutput, *kubernetes.Configuration,
			]((&svc.NodeTaintResource{}).ResourceDefinition()),
			"resource-quota": runtime.MakeResource[
				svc.ResourceQuotaResource, *svc.ResourceQuotaResourceOutput, *kubernetes.Configuration,
			]((&svc.ResourceQuotaResource{}).ResourceDefinition()),
			"persistent-volume": svc.PersistentVolumeRegistration[
				svc.PersistentVolumeResource, *svc.PersistentVolumeResourceOutput,
			](pv, pv.Read, pv.KnownReplacementReasons),
			"persistent-volume-claim": svc.PersistentVolumeClaimRegistration[
				svc.PersistentVolumeClaimResource, *svc.PersistentVolumeClaimResourceOutput,
			](pvc, pvc.Read, pvc.KnownReplacementReasons),
			"default-service-account": runtime.MakeResource[
				svc.DefaultServiceAccountResource, *svc.DefaultServiceAccountResourceOutput,
				*kubernetes.Configuration,
			]((&svc.DefaultServiceAccountResource{}).ResourceDefinition()),
			"service-account": runtime.MakeResource[
				svc.ServiceAccountResource, *svc.ServiceAccountResourceOutput, *kubernetes.Configuration,
			]((&svc.ServiceAccountResource{}).ResourceDefinition()),
			"secret-data": runtime.MakeResource[
				svc.SecretDataResource, *svc.SecretDataResourceOutput, *kubernetes.Configuration,
			]((&svc.SecretDataResource{}).ResourceDefinition()),
			"secret": runtime.MakeResource[
				svc.SecretResource, *svc.SecretResourceOutput, *kubernetes.Configuration,
			]((&svc.SecretResource{}).ResourceDefinition()),
			"replication-controller": svc.ReplicationControllerRegistration[
				svc.ReplicationControllerResource, *svc.ReplicationControllerResourceOutput,
			](rc, rc.Read, rc.KnownReplacementReasons),
			"pod": svc.PodRegistration[svc.PodResource, *svc.PodResourceOutput](
				pod, pod.Read, pod.KnownReplacementReasons),
			"service": runtime.MakeResource[
				svc.ServiceResource, *svc.ServiceResourceOutput, *kubernetes.Configuration,
			]((&svc.ServiceResource{}).ResourceDefinition()),
			"namespace": runtime.MakeResource[
				svc.NamespaceResource, *svc.NamespaceResourceOutput, *kubernetes.Configuration,
			]((&svc.NamespaceResource{}).ResourceDefinition()),
			"config-map": runtime.MakeResource[
				svc.ConfigMapResource, *svc.ConfigMapResourceOutput, *kubernetes.Configuration,
			]((&svc.ConfigMapResource{}).ResourceDefinition()),
		},
	}
}
