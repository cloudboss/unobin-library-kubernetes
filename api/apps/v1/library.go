package v1

import (
	"github.com/cloudboss/unobin/pkg/runtime"

	"github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	svc "github.com/cloudboss/unobin-library-kubernetes/internal/api/apps/v1"
)

func Library() *runtime.Library {
	statefulSet := runtime.MakeResource[
		svc.StatefulSetResource, *svc.StatefulSetResourceOutput, *kubernetes.Configuration,
	]((&svc.StatefulSetResource{}).ResourceDefinition())
	return &runtime.Library{
		Name:        "kubernetes-apps-v1",
		Description: "Kubernetes apps/v1 objects for Unobin.",
		Compatibility: runtime.LibraryCompatibility{
			RequiredAPI:            "1.2",
			SuggestedUnobinVersion: "v0.15.0-a.11",
		},
		Configuration: kubernetes.LibraryConfiguration(),
		DataSources: map[string]runtime.DataSourceRegistration{
			"daemon-set": runtime.MakeDataSource[
				svc.DaemonSetDataSource, *svc.DaemonSetDataSourceOutput, *kubernetes.Configuration,
			](),
			"stateful-set": runtime.MakeDataSource[
				svc.StatefulSetDataSource, *svc.StatefulSetDataSourceOutput, *kubernetes.Configuration,
			](),
			"deployment": runtime.MakeDataSource[
				svc.DeploymentDataSource, *svc.DeploymentDataSourceOutput, *kubernetes.Configuration,
			](),
		},
		Actions: map[string]runtime.ActionRegistration{
			"scale": runtime.MakeAction[
				svc.ScaleAction, *svc.ScaleActionOutput, *kubernetes.Configuration,
			](),
			"rollout-status": runtime.MakeAction[
				svc.RolloutStatusAction, *svc.RolloutStatusActionOutput, *kubernetes.Configuration,
			](),
			"rollout-restart": runtime.MakeAction[
				svc.RolloutRestartAction, *svc.RolloutRestartActionOutput, *kubernetes.Configuration,
			](),
		},
		Resources: map[string]runtime.ResourceRegistration{
			"stateful-set": svc.StatefulSetRegistration[
				svc.StatefulSetResource, *svc.StatefulSetResourceOutput,
			](statefulSet, statefulSet.Read, statefulSet.KnownReplacementReasons),
			"daemon-set": runtime.MakeResource[
				svc.DaemonSetResource, *svc.DaemonSetResourceOutput, *kubernetes.Configuration,
			]((&svc.DaemonSetResource{}).ResourceDefinition()),
			"deployment": runtime.MakeResource[
				svc.DeploymentResource, *svc.DeploymentResourceOutput, *kubernetes.Configuration,
			]((&svc.DeploymentResource{}).ResourceDefinition()),
		},
	}
}
