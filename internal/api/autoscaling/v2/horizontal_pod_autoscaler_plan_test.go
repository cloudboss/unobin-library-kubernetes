package v2

import (
	"testing"

	"github.com/cloudboss/unobin/pkg/lang"
	"github.com/cloudboss/unobin/pkg/runtime"
	"github.com/stretchr/testify/require"

	config "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	"github.com/cloudboss/unobin-library-kubernetes/internal/testutil"
)

func hpaResourceRegistration() runtime.ResourceRegistration {
	base := runtime.MakeResource[
		HorizontalPodAutoscalerResource, *HorizontalPodAutoscalerResourceOutput,
		*config.Configuration,
	]((&HorizontalPodAutoscalerResource{}).ResourceDefinition())
	return HorizontalPodAutoscalerRegistration[HorizontalPodAutoscalerResource,
		*HorizontalPodAutoscalerResourceOutput](base, base.Read, base.KnownReplacementReasons)
}

func hpaConstraintSpecs(t *testing.T) []lang.ConstraintSpec {
	t.Helper()
	schema := testutil.ReadLibrarySchema(t, "../../../../api/autoscaling/v2")
	constraints := schema.Resources["horizontal-pod-autoscaler"].Constraints
	require.NotEmpty(t, constraints)
	return constraints
}
