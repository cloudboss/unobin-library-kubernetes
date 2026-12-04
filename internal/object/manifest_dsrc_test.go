package object

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	config "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
)

func TestManifestDataSource(t *testing.T) {
	value := map[string]any{
		"apiVersion": "example.test/v1", "kind": "Widget",
		"metadata": map[string]any{
			"name": "example", "namespace": "team",
			"labels": map[string]any{"example.test/label": "retained"},
		},
		"spec":   map[string]any{"serial": int64(9007199254740993), "nested": []any{nil, false}},
		"status": map[string]any{"phase": "Ready"},
	}
	d := ManifestDataSource{Value: value}
	out, err := d.Read(t.Context(), &config.Configuration{Server: new("invalid://unused")})
	require.NoError(t, err)
	requireManifest(t, value, &out.Manifest)
	require.Equal(t, "example", out.Manifest.Metadata.Name)
	out.Manifest.Extra["spec"].(map[string]any)["serial"] = int64(1)
	require.Equal(t, int64(9007199254740993), value["spec"].(map[string]any)["serial"])
}

func TestManifestDataSourceRejectsInvalidObjects(t *testing.T) {
	for _, value := range []any{
		nil, true, 1, "apiVersion: v1", []any{}, map[string]any{},
		map[string]any{"apiVersion": "v1", "kind": "ConfigMap"},
		map[string]any{"apiVersion": "a/b/c", "kind": "ConfigMap",
			"metadata": map[string]any{"name": "example"}},
		map[string]any{"apiVersion": "v1", "kind": "ConfigMap",
			"metadata": map[string]any{"name": true}},
		map[string]any{"apiVersion": "v1", "kind": "ConfigMap",
			"metadata": map[string]any{"name": "example", "namespace": 1}},
		map[string]any{"apiVersion": "v1", "kind": "ConfigMap",
			"metadata": map[string]any{"name": "example"}, "data": math.NaN()},
	} {
		d := ManifestDataSource{Value: value}
		out, err := d.Read(t.Context(), nil)
		require.Error(t, err, "%#v", value)
		require.Nil(t, out)
	}
}
