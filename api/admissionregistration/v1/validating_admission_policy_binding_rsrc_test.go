package v1

import (
	"reflect"
	"testing"

	"github.com/cloudboss/unobin/pkg/runtime"
	"github.com/stretchr/testify/require"

	config "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
)

func TestBindingIdentityDefinition(t *testing.T) {
	reg := Library().Resources["validating-admission-policy-binding"]
	id, err := reg.StableID(nil, map[string]any{"server": "https://saved", "uid": "uid"})
	require.NoError(t, err)
	require.Equal(t, "https://saved/uid", *id)
	_, err = reg.StableID(nil, map[string]any{})
	require.Error(t, err)
	before := map[string]any{"metadata": map[string]any{"name": "binding"}}
	receiver := reg.NewReceiver()
	require.NoError(t, runtime.Decode(receiver, before))
	method := reflect.ValueOf(reg).MethodByName("ReplacementReasons")
	prior := reflect.New(method.Type().In(2)).Elem()
	prior.FieldByName("Inputs").Set(reflect.ValueOf(before))
	prior.FieldByName("Configuration").Set(reflect.ValueOf(map[string]any{}))
	for _, field := range []string{"server", "kubeconfig", "current-context", "namespace", "token"} {
		current := &config.Configuration{}
		require.NoError(t, runtime.Decode(current, map[string]any{field: "changed"}))
		result := method.Call([]reflect.Value{
			reflect.ValueOf(receiver), reflect.ValueOf(current), prior,
		})
		require.True(t, result[1].IsNil(), "%v", result[1])
		reasons := result[0].Interface().([]string)
		if field == "namespace" || field == "token" {
			require.Empty(t, reasons)
		} else {
			require.Equal(t, []string{field}, reasons)
		}
	}
}
