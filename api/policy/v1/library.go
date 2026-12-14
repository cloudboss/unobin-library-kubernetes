package v1

import (
	"github.com/cloudboss/unobin/pkg/runtime"

	"github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	policy "github.com/cloudboss/unobin-library-kubernetes/internal/api/policy/v1"
)

func Library() *runtime.Library {
	return &runtime.Library{
		Name:        "kubernetes-policy-v1",
		Description: "Kubernetes policy/v1 objects for Unobin.",
		Compatibility: runtime.LibraryCompatibility{
			RequiredAPI:            "1.2",
			SuggestedUnobinVersion: "v0.15.0-a.11",
		},
		Configuration: kubernetes.LibraryConfiguration(),
		Actions: map[string]runtime.ActionRegistration{
			"evict-pod": runtime.MakeAction[policy.EvictPodAction,
				*policy.EvictPodActionOutput, *kubernetes.Configuration](),
		},
		Resources: map[string]runtime.ResourceRegistration{
			"pod-disruption-budget": runtime.MakeResource[
				policy.PodDisruptionBudgetResource, *policy.PodDisruptionBudgetResourceOutput,
				*kubernetes.Configuration,
			]((&policy.PodDisruptionBudgetResource{}).ResourceDefinition()),
		},
	}
}
