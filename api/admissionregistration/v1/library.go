package v1

import (
	"github.com/cloudboss/unobin/pkg/runtime"

	"github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	svc "github.com/cloudboss/unobin-library-kubernetes/internal/api/admissionregistration/v1"
)

func Library() *runtime.Library {
	policy := runtime.MakeResource[
		svc.ValidatingAdmissionPolicyResource, *svc.ValidatingAdmissionPolicyResourceOutput,
		*kubernetes.Configuration,
	]((&svc.ValidatingAdmissionPolicyResource{}).ResourceDefinition())
	return &runtime.Library{
		Name:        "kubernetes-admissionregistration-v1",
		Description: "Kubernetes admissionregistration/v1 objects for Unobin.",
		Compatibility: runtime.LibraryCompatibility{
			RequiredAPI:            "1.2",
			SuggestedUnobinVersion: "v0.15.0-a.11",
		},
		Configuration: kubernetes.LibraryConfiguration(),
		DataSources: map[string]runtime.DataSourceRegistration{
			"mutating-webhook-configuration": runtime.MakeDataSource[
				svc.MutatingWebhookConfigurationDataSource,
				*svc.MutatingWebhookConfigurationDataSourceOutput,
				*kubernetes.Configuration,
			](),
		},
		Resources: map[string]runtime.ResourceRegistration{
			"validating-admission-policy-binding": runtime.MakeResource[
				svc.ValidatingAdmissionPolicyBindingResource,
				*svc.ValidatingAdmissionPolicyBindingResourceOutput,
				*kubernetes.Configuration,
			]((&svc.ValidatingAdmissionPolicyBindingResource{}).ResourceDefinition()),
			"validating-admission-policy": svc.ValidatingAdmissionPolicyRegistration[
				svc.ValidatingAdmissionPolicyResource, *svc.ValidatingAdmissionPolicyResourceOutput,
			](policy, policy.Read, policy.KnownReplacementReasons),
			"validating-webhook-configuration": runtime.MakeResource[
				svc.ValidatingWebhookConfigurationResource,
				*svc.ValidatingWebhookConfigurationResourceOutput,
				*kubernetes.Configuration,
			]((&svc.ValidatingWebhookConfigurationResource{}).ResourceDefinition()),
			"mutating-webhook-configuration": runtime.MakeResource[
				svc.MutatingWebhookConfigurationResource,
				*svc.MutatingWebhookConfigurationResourceOutput,
				*kubernetes.Configuration,
			]((&svc.MutatingWebhookConfigurationResource{}).ResourceDefinition()),
		},
	}
}
