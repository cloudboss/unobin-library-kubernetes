package dynamic

import (
	"reflect"
	"testing"

	"github.com/cloudboss/unobin/pkg/runtime"
	"github.com/cloudboss/unobin/pkg/sdk/cfg"
	"github.com/cloudboss/unobin/pkg/typecheck"
	"github.com/stretchr/testify/require"

	config "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	svc "github.com/cloudboss/unobin-library-kubernetes/internal/object"
	"github.com/cloudboss/unobin-library-kubernetes/internal/testutil"
)

func TestLibrary(t *testing.T) {
	lib := Library()
	require.Equal(t, "kubernetes-dynamic", lib.Name)
	require.Equal(t, reflect.TypeFor[*config.Configuration](), lib.Configuration.ValueType())
	require.Equal(t, reflect.TypeFor[*svc.ObjectResourceOutput](),
		lib.Resources["object"].OutputType())
	require.True(t, lib.Resources["object"].HasStableID())
	require.Equal(t, 2, lib.Resources["object"].SchemaVersion())
	receiver := lib.Resources["object"].NewReceiver().(*svc.ObjectResource)
	require.Error(t, lib.Resources["object"].ValidateInputs(t.Context(), receiver, nil))
	require.NoError(t, runtime.Decode(receiver, map[string]any{
		"manifest": map[string]any{"apiVersion": "v1", "kind": "ConfigMap",
			"metadata": map[string]any{"name": "example"}},
	}))
	require.NoError(t, lib.Resources["object"].ValidateInputs(t.Context(), receiver, nil))
	equal, err := lib.Resources["object"].InputsEqual(receiver, map[string]any{
		"manifest": map[string]any{"kind": "ConfigMap", "apiVersion": "v1",
			"metadata": map[string]any{"name": "example"}},
	})
	require.NoError(t, err)
	require.True(t, equal)
}

func TestLibrarySchema(t *testing.T) {
	schema := testutil.ReadLibrarySchema(t, ".")
	view, err := cfg.View(config.LibraryConfiguration())
	require.NoError(t, err)
	require.Equal(t, view.SchemaDigest, schema.ConfigurationDigest)
	manifest := typecheck.TOpenObject([]typecheck.ObjectField{
		{Name: "apiVersion", Type: typecheck.TString()},
		{Name: "kind", Type: typecheck.TString()},
		{Name: "metadata", Type: typecheck.TOpenObject([]typecheck.ObjectField{
			{Name: "name", Type: typecheck.TString()},
			{Name: "namespace", Type: typecheck.TString(), Optional: true},
		})},
	})
	require.Equal(t, map[string]typecheck.Type{
		"manifest":        manifest,
		"field-manager":   typecheck.TOptional(typecheck.TString()),
		"force-conflicts": typecheck.TOptional(typecheck.TBoolean()),
		"delete-timeout":  typecheck.TOptional(typecheck.TString()),
	}, schema.Resources["object"].Inputs)
	require.Empty(t, schema.Resources["object"].SensitiveInputs)
	require.Equal(t, typecheck.TString(), schema.Resources["object"].Outputs["api-version"])
	require.NotContains(t, schema.Resources["object"].Outputs, "apiVersion")
	require.Empty(t, schema.Resources["object"].SensitiveOutputs)
	require.Equal(t, typecheck.TOptional(manifest), schema.DataSources["object"].Outputs["object"])
	require.Equal(t, map[string]typecheck.Type{
		"api-version":    typecheck.TString(),
		"kind":           typecheck.TString(),
		"namespace":      typecheck.TOptional(typecheck.TString()),
		"label-selector": typecheck.TOptional(typecheck.TString()),
		"field-selector": typecheck.TOptional(typecheck.TString()),
		"limit":          typecheck.TOptional(typecheck.TInteger()),
	}, schema.DataSources["objects"].Inputs)
	require.Equal(t, typecheck.TOptional(typecheck.TList(manifest)),
		schema.DataSources["objects"].Outputs["objects"])
	require.Empty(t, schema.DataSources["object"].SensitiveOutputs)
	require.Empty(t, schema.DataSources["objects"].SensitiveOutputs)
	require.Equal(t, map[string]typecheck.Type{"value": typecheck.TOpaque()},
		schema.DataSources["manifest"].Inputs)
	require.Equal(t, map[string]typecheck.Type{"manifest": manifest},
		schema.DataSources["manifest"].Outputs)
	require.Empty(t, schema.DataSources["manifest"].SensitiveInputs)
	require.Empty(t, schema.DataSources["manifest"].SensitiveOutputs)
}

func TestObjectManifestComparison(t *testing.T) {
	reg := Library().Resources["object"]
	before := map[string]any{
		"apiVersion": "example.test/v1", "kind": "Widget",
		"metadata": map[string]any{"name": "example", "namespace": "default"},
		"spec":     map[string]any{"replicas": int64(2)},
	}
	receiver := reg.NewReceiver().(*svc.ObjectResource)
	require.NoError(t, runtime.Decode(receiver, map[string]any{"manifest": before}))
	after := map[string]any{
		"kind": "Widget", "apiVersion": "example.test/v1",
		"spec":     map[string]any{"replicas": float64(2)},
		"metadata": map[string]any{"namespace": "default", "name": "example"},
	}
	equal, err := reg.InputsEqual(receiver, map[string]any{"manifest": after})
	require.NoError(t, err)
	require.True(t, equal)
	after["spec"] = map[string]any{"replicas": 3}
	equal, err = reg.InputsEqual(receiver, map[string]any{"manifest": after})
	require.NoError(t, err)
	require.False(t, equal)
	pending := map[string][]string{"manifest": {"input.manifest"}}
	equal, err = reg.KnownInputsEqual(receiver, map[string]any{}, pending)
	require.NoError(t, err)
	require.True(t, equal)
	require.Contains(t, reg.PendingReplacementReasons(pending, false), "manifest")

	// The runtime's prior argument is private; construct its public maps by reflection.
	method := reflect.ValueOf(reg).MethodByName("ReplacementReasons")
	p := reflect.New(method.Type().In(2)).Elem()
	p.FieldByName("Inputs").Set(reflect.ValueOf(map[string]any{"manifest": before}))
	p.FieldByName("Outputs").Set(reflect.ValueOf(map[string]any{"uid": "saved"}))
	call := func() []string {
		result := method.Call([]reflect.Value{
			reflect.ValueOf(receiver), reflect.ValueOf(&config.Configuration{}), p,
		})
		require.True(t, result[1].IsNil(), "%v", result[1].Interface())
		return result[0].Interface().([]string)
	}
	require.Empty(t, call())
	for _, key := range []string{"apiVersion", "kind", "name", "namespace"} {
		t.Run(key, func(t *testing.T) {
			changed := map[string]any{
				"apiVersion": "example.test/v1", "kind": "Widget",
				"metadata": map[string]any{"name": "example", "namespace": "default"},
			}
			if key == "name" || key == "namespace" {
				changed["metadata"].(map[string]any)[key] = "other"
			} else {
				changed[key] = "other"
			}
			require.NoError(t, runtime.Decode(receiver, map[string]any{"manifest": changed}))
			require.Contains(t, call(), "manifest")
		})
	}
}

func TestObjectManifestInputTypes(t *testing.T) {
	reg := Library().Resources["object"]
	for _, value := range []any{
		"apiVersion: v1\nkind: ConfigMap", true, 1, []any{},
		map[string]any{"apiVersion": 1},
		map[string]any{"kind": true},
		map[string]any{"metadata": "example"},
		map[string]any{"metadata": map[string]any{"name": 1}},
		map[string]any{"metadata": map[string]any{"namespace": true}},
	} {
		require.Error(t, runtime.Decode(reg.NewReceiver(), map[string]any{"manifest": value}),
			"%#v", value)
	}
}
