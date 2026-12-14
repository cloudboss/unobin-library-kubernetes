package v1

import (
	"github.com/cloudboss/unobin/pkg/runtime"

	"github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	svc "github.com/cloudboss/unobin-library-kubernetes/internal/api/autoscaling/v1"
)

func Library() *runtime.Library {
	base := runtime.MakeResource[
		svc.HorizontalPodAutoscalerResource, *svc.HorizontalPodAutoscalerResourceOutput,
		*kubernetes.Configuration,
	]((&svc.HorizontalPodAutoscalerResource{}).ResourceDefinition())
	return &runtime.Library{
		Name:        "kubernetes-autoscaling-v1",
		Description: "Kubernetes autoscaling/v1 objects for Unobin.",
		Compatibility: runtime.LibraryCompatibility{
			RequiredAPI:            "1.2",
			SuggestedUnobinVersion: "v0.15.0-a.11",
		},
		Configuration: kubernetes.LibraryConfiguration(),
		Resources: map[string]runtime.ResourceRegistration{
			"horizontal-pod-autoscaler": svc.HorizontalPodAutoscalerRegistration[
				svc.HorizontalPodAutoscalerResource, *svc.HorizontalPodAutoscalerResourceOutput,
			](
				base, base.Read, base.KnownReplacementReasons),
		},
	}
}
