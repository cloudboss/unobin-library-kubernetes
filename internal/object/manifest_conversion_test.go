package object

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func requireManifest(t *testing.T, want map[string]any, got *Manifest) {
	t.Helper()
	require.NotNil(t, got)
	obj, err := got.object()
	require.NoError(t, err)
	require.Equal(t, want, obj.Object)
}

func requireManifests(t *testing.T, want []map[string]any, got *[]Manifest) {
	t.Helper()
	require.NotNil(t, got)
	objects := make([]map[string]any, 0, len(*got))
	for _, manifest := range *got {
		obj, err := manifest.object()
		require.NoError(t, err)
		objects = append(objects, obj.Object)
	}
	require.Equal(t, want, objects)
}

func TestManifestConversion(t *testing.T) {
	input := map[string]any{
		"apiVersion": "example.test/v1", "kind": "Widget",
		"metadata": map[string]any{
			"name": "example", "namespace": "team",
			"labels":          map[string]any{"example.test/label": "retained"},
			"ownerReferences": []any{map[string]any{"name": "owner"}},
		},
		"spec": map[string]any{
			"serial": int64(9007199254740993),
			"nested": []any{nil, false, "text", map[string]any{}},
		},
		"status": map[string]any{"phase": "Ready"},
	}
	decoded, err := DecodeManifest(input)
	require.NoError(t, err)
	require.Equal(t, "example.test/v1", decoded.APIVersion)
	require.Equal(t, "example", decoded.Metadata.Name)
	require.Equal(t, new("team"), decoded.Metadata.Namespace)
	require.Equal(t, input["spec"], decoded.Extra["spec"])
	obj, err := decoded.object()
	require.NoError(t, err)
	require.Equal(t, input, obj.Object)
	obj.Object["spec"].(map[string]any)["serial"] = int64(1)
	require.Equal(t, int64(9007199254740993), decoded.Extra["spec"].(map[string]any)["serial"])

	withoutNamespace := Manifest{APIVersion: "v1", Kind: "Namespace",
		Metadata: ManifestMetadata{Name: "example"}}
	obj, err = withoutNamespace.object()
	require.NoError(t, err)
	require.Equal(t, map[string]any{
		"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "example"},
	}, obj.Object)
}

func TestManifestConversionRejectsInvalidFields(t *testing.T) {
	for _, value := range []any{nil, "{}", true, 1, []any{}, map[string]any(nil)} {
		_, err := DecodeManifest(value)
		require.Error(t, err, "%#v", value)
	}
	for _, fields := range []map[string]any{
		{"apiVersion": 1}, {"kind": true}, {"metadata": "name"},
		{"metadata": map[string]any{"name": 1}},
		{"metadata": map[string]any{"namespace": true}},
	} {
		_, err := DecodeManifest(fields)
		require.Error(t, err, "%#v", fields)
	}
	for _, key := range []string{"apiVersion", "kind", "metadata"} {
		m := Manifest{Extra: map[string]any{key: "collision"}}
		_, err := m.object()
		require.ErrorContains(t, err, key)
	}
	for _, key := range []string{"name", "namespace"} {
		m := Manifest{Metadata: ManifestMetadata{Extra: map[string]any{key: "collision"}}}
		_, err := m.object()
		require.ErrorContains(t, err, key)
	}
}

func TestManifestEquality(t *testing.T) {
	left, err := DecodeManifest(map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "example"},
		"data": map[string]any{"integer": int64(2), "null": nil},
	})
	require.NoError(t, err)
	right, err := DecodeManifest(map[string]any{
		"kind": "ConfigMap", "apiVersion": "v1", "metadata": map[string]any{"name": "example"},
		"data": map[string]any{"null": nil, "integer": float64(2)},
	})
	require.NoError(t, err)
	require.True(t, equalManifests(left, right))
	right.Extra["data"].(map[string]any)["integer"] = int64(3)
	require.False(t, equalManifests(left, right))
	right.Extra["kind"] = "collision"
	require.False(t, equalManifests(right, right))
}
