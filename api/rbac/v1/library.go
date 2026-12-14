package v1

import (
	"github.com/cloudboss/unobin/pkg/runtime"

	"github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	svc "github.com/cloudboss/unobin-library-kubernetes/internal/api/rbac/v1"
)

func Library() *runtime.Library {
	role := runtime.MakeResource[
		svc.RoleResource, *svc.RoleResourceOutput, *kubernetes.Configuration,
	]((&svc.RoleResource{}).ResourceDefinition())
	roleBinding := runtime.MakeResource[
		svc.RoleBindingResource, *svc.RoleBindingResourceOutput, *kubernetes.Configuration,
	]((&svc.RoleBindingResource{}).ResourceDefinition())
	clusterRole := runtime.MakeResource[
		svc.ClusterRoleResource, *svc.ClusterRoleResourceOutput, *kubernetes.Configuration,
	]((&svc.ClusterRoleResource{}).ResourceDefinition())
	clusterRoleBinding := runtime.MakeResource[
		svc.ClusterRoleBindingResource, *svc.ClusterRoleBindingResourceOutput, *kubernetes.Configuration,
	]((&svc.ClusterRoleBindingResource{}).ResourceDefinition())
	return &runtime.Library{
		Name:        "kubernetes-rbac-v1",
		Description: "Kubernetes rbac/v1 objects for Unobin.",
		Compatibility: runtime.LibraryCompatibility{
			RequiredAPI:            "1.2",
			SuggestedUnobinVersion: "v0.15.0-a.11",
		},
		Configuration: kubernetes.LibraryConfiguration(),
		DataSources: map[string]runtime.DataSourceRegistration{
			"cluster-role-binding": runtime.MakeDataSource[
				svc.ClusterRoleBindingDataSource, *svc.ClusterRoleBindingDataSourceOutput,
				*kubernetes.Configuration,
			](),
			"cluster-role": runtime.MakeDataSource[
				svc.ClusterRoleDataSource, *svc.ClusterRoleDataSourceOutput, *kubernetes.Configuration,
			](),
			"role-binding": runtime.MakeDataSource[
				svc.RoleBindingDataSource, *svc.RoleBindingDataSourceOutput, *kubernetes.Configuration,
			](),
			"role": runtime.MakeDataSource[
				svc.RoleDataSource, *svc.RoleDataSourceOutput, *kubernetes.Configuration,
			](),
		},
		Resources: map[string]runtime.ResourceRegistration{
			"cluster-role-binding": svc.ClusterRoleBindingRegistration[
				svc.ClusterRoleBindingResource, *svc.ClusterRoleBindingResourceOutput,
			](clusterRoleBinding, clusterRoleBinding.Read, clusterRoleBinding.KnownReplacementReasons),
			"cluster-role": svc.ClusterRoleRegistration[
				svc.ClusterRoleResource, *svc.ClusterRoleResourceOutput,
			](clusterRole, clusterRole.Read, clusterRole.KnownReplacementReasons),
			"role-binding": svc.RoleBindingRegistration[
				svc.RoleBindingResource, *svc.RoleBindingResourceOutput,
			](roleBinding, roleBinding.Read, roleBinding.KnownReplacementReasons),
			"role": svc.RoleRegistration[
				svc.RoleResource, *svc.RoleResourceOutput,
			](role, role.Read, role.KnownReplacementReasons),
		},
	}
}
