package object

import (
	"context"
	"fmt"

	"github.com/cloudboss/unobin/pkg/constraint"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	config "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
)

type ObjectsDataSource struct {
	APIVersion    string
	Kind          string
	Namespace     *string
	LabelSelector *string
	FieldSelector *string
	Limit         *int64
}

type ObjectsDataSourceOutput struct {
	Objects *[]Manifest
}

func (d ObjectsDataSource) Constraints() []constraint.Constraint {
	return []constraint.Constraint{
		constraint.Must(constraint.IsMatch(d.APIVersion, `^[^/]*/?[^/]*$`)),
	}
}

func (d *ObjectsDataSource) listOptions() metav1.ListOptions {
	options := metav1.ListOptions{}
	if d.LabelSelector != nil {
		options.LabelSelector = *d.LabelSelector
	}
	if d.FieldSelector != nil {
		options.FieldSelector = *d.FieldSelector
	}
	if d.Limit != nil {
		options.Limit = *d.Limit
	}
	return options
}

func (d *ObjectsDataSource) Read(
	ctx context.Context, c *config.Configuration,
) (*ObjectsDataSourceOutput, error) {
	resource, err := lookupResource(ctx, c, d.APIVersion, d.Kind, d.Namespace)
	if err != nil {
		return nil, err
	}
	page, err := resource.List(ctx, d.listOptions())
	if apierrors.IsNotFound(err) {
		return &ObjectsDataSourceOutput{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list Kubernetes %s: %w", d.Kind, err)
	}
	items := make([]Manifest, 0, len(page.Items))
	for _, item := range page.Items {
		manifest, err := DecodeManifest(item.Object)
		if err != nil {
			return nil, err
		}
		items = append(items, manifest)
	}
	return &ObjectsDataSourceOutput{Objects: &items}, nil
}
