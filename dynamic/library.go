package dynamic

import (
	"github.com/cloudboss/unobin/pkg/runtime"

	"github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	svc "github.com/cloudboss/unobin-library-kubernetes/internal/object"
)

func Library() *runtime.Library {
	env := runtime.MakeResource[
		svc.EnvResource, *svc.EnvResourceOutput, *kubernetes.Configuration,
	]((&svc.EnvResource{}).ResourceDefinition())
	return &runtime.Library{
		Name:        "kubernetes-dynamic",
		Description: "Kubernetes objects for Unobin.",
		Compatibility: runtime.LibraryCompatibility{
			RequiredAPI:            "1.2",
			SuggestedUnobinVersion: "v0.15.0-a.11",
		},
		Configuration: kubernetes.LibraryConfiguration(),
		Actions: map[string]runtime.ActionRegistration{
			"wait": runtime.MakeAction[
				svc.WaitAction, *svc.WaitActionOutput, *kubernetes.Configuration,
			](),
		},
		DataSources: map[string]runtime.DataSourceRegistration{
			"manifest": runtime.MakeDataSource[
				svc.ManifestDataSource, *svc.ManifestDataSourceOutput, *kubernetes.Configuration,
			](),
			"api-resources": runtime.MakeDataSource[
				svc.APIResourcesDataSource, *svc.APIResourcesDataSourceOutput, *kubernetes.Configuration,
			](),
			"objects": runtime.MakeDataSource[
				svc.ObjectsDataSource, *svc.ObjectsDataSourceOutput, *kubernetes.Configuration,
			](),
			"object": runtime.MakeDataSource[
				svc.ObjectDataSource, *svc.ObjectDataSourceOutput, *kubernetes.Configuration,
			](),
		},
		Resources: map[string]runtime.ResourceRegistration{
			"annotations": runtime.MakeResource[
				svc.AnnotationsResource, *svc.AnnotationsResourceOutput, *kubernetes.Configuration,
			]((&svc.AnnotationsResource{}).ResourceDefinition()),
			"env": svc.EnvRegistration[svc.EnvResource, *svc.EnvResourceOutput](
				env, env.Read, env.KnownReplacementReasons),
			"labels": runtime.MakeResource[
				svc.LabelsResource, *svc.LabelsResourceOutput, *kubernetes.Configuration,
			]((&svc.LabelsResource{}).ResourceDefinition()),
			"object": runtime.MakeResource[
				svc.ObjectResource, *svc.ObjectResourceOutput, *kubernetes.Configuration,
			]((&svc.ObjectResource{}).ResourceDefinition()),
		},
	}
}
