package v1

import (
	"testing"

	"github.com/cloudboss/unobin/pkg/runtime"
	"github.com/stretchr/testify/require"

	config "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	svc "github.com/cloudboss/unobin-library-kubernetes/internal/api/core/v1"
)

func nodeTaintInputs(server, name string, taints []svc.NodeTaint) map[string]any {
	return map[string]any{
		"server": server, "manager": nil, "force": nil,
		"object": map[string]any{
			"metadata": map[string]any{"name": name},
			"spec":     map[string]any{"taints": nodeTaintValues(taints)},
		},
	}
}

func nodeTaintValues(taints []svc.NodeTaint) []any {
	out := make([]any, 0, len(taints))
	for _, taint := range taints {
		out = append(out, map[string]any{
			"key": taint.Key, "value": taint.Value, "effect": taint.Effect,
		})
	}
	return out
}

func TestNodeTaintReplaceTargetBinding(t *testing.T) {
	reg := Library().Resources["node-taint"]
	taints := []svc.NodeTaint{{Key: "example.com/a", Effect: "NoExecute"}}
	object := nodeTaintInputs("unused", "node", taints)["object"]
	inputs := map[string]any{"object": object}
	for _, field := range []string{"server", "kubeconfig", "current-context"} {
		t.Run(field, func(t *testing.T) {
			c := &config.Configuration{}
			require.NoError(t, runtime.Decode(c, map[string]any{field: "changed"}))
			require.Equal(t, []string{field}, replacementReasons(t, reg, inputs, inputs,
				nil, nil, map[string]any{field: "saved"}, c))
		})
	}
}
