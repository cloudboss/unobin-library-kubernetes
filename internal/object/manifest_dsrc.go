package object

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/runtime/schema"

	config "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
)

// ManifestDataSource converts a decoded JSON or YAML object to a typed manifest.
// It does not connect to Kubernetes.
// Use the typed core/v1 secret construct for secrets; manifests are not sensitive.
type ManifestDataSource struct {
	Value any
}

type ManifestDataSourceOutput struct {
	Manifest Manifest
}

func (d *ManifestDataSource) Read(
	_ context.Context, _ *config.Configuration,
) (*ManifestDataSourceOutput, error) {
	obj, err := structuredManifest(d.Value)
	if err != nil {
		return nil, err
	}
	manifest, err := DecodeManifest(obj.Object)
	if err != nil {
		return nil, err
	}
	if manifest.APIVersion == "" || manifest.Kind == "" || manifest.Metadata.Name == "" {
		return nil, fmt.Errorf("manifest requires apiVersion, kind, and metadata.name")
	}
	if _, err := schema.ParseGroupVersion(manifest.APIVersion); err != nil {
		return nil, fmt.Errorf("invalid manifest apiVersion: %w", err)
	}
	return &ManifestDataSourceOutput{Manifest: manifest}, nil
}
