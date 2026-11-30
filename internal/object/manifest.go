package object

import (
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/cloudboss/unobin/pkg/structdecode"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	kjson "k8s.io/apimachinery/pkg/util/json"
)

// Manifest preserves native Kubernetes names and arbitrary object fields.
type Manifest struct {
	APIVersion string `ub:"apiVersion"`
	Kind       string
	Metadata   ManifestMetadata
	Extra      map[string]any `ub:",remain"`
}

type ManifestMetadata struct {
	Name      string
	Namespace *string
	Extra     map[string]any `ub:",remain"`
}

func DecodeManifest(value any) (Manifest, error) {
	fields, ok := value.(map[string]any)
	if !ok || fields == nil {
		return Manifest{}, fmt.Errorf("manifest must be one structured Kubernetes object")
	}
	var manifest Manifest
	if err := structdecode.Decode(&manifest, fields); err != nil {
		return Manifest{}, fmt.Errorf("decode Kubernetes manifest: %w", err)
	}
	return manifest, nil
}

func (m Manifest) object() (*unstructured.Unstructured, error) {
	metadata := map[string]any{"name": m.Metadata.Name}
	if m.Metadata.Namespace != nil {
		metadata["namespace"] = *m.Metadata.Namespace
	}
	for key, value := range m.Metadata.Extra {
		if key == "name" || key == "namespace" {
			return nil, fmt.Errorf("manifest metadata extra field conflicts with %s", key)
		}
		metadata[key] = value
	}
	fields := map[string]any{"apiVersion": m.APIVersion, "kind": m.Kind, "metadata": metadata}
	for key, value := range m.Extra {
		if key == "apiVersion" || key == "kind" || key == "metadata" {
			return nil, fmt.Errorf("manifest extra field conflicts with %s", key)
		}
		fields[key] = value
	}
	return structuredManifest(fields)
}

func equalManifests(left, right Manifest) bool {
	a, aErr := left.object()
	b, bErr := right.object()
	return aErr == nil && bErr == nil && reflect.DeepEqual(a.Object, b.Object)
}

func structuredManifest(manifest any) (*unstructured.Unstructured, error) {
	if _, ok := manifest.(map[string]any); !ok || manifest == nil {
		return nil, fmt.Errorf("manifest must be one structured Kubernetes object")
	}
	encoded, err := json.Marshal(manifest)
	if err != nil {
		return nil, fmt.Errorf("encode Kubernetes manifest: %w", err)
	}
	var value map[string]any
	if err := kjson.Unmarshal(encoded, &value); err != nil {
		return nil, fmt.Errorf("decode Kubernetes manifest: %w", err)
	}
	if value == nil {
		return nil, fmt.Errorf("manifest must be one structured Kubernetes object")
	}
	return &unstructured.Unstructured{Object: value}, nil
}
