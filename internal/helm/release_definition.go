package helm

import (
	"context"
	"encoding/json"

	"github.com/cloudboss/unobin/pkg/runtime"

	config "github.com/cloudboss/unobin-library-kubernetes/config/helm"
)

func (r *ReleaseResource) ResourceDefinition() runtime.ResourceDefinition[
	ReleaseResource, *ReleaseResourceOutput, *config.Configuration,
] {
	return runtime.ResourceDefinition[
		ReleaseResource, *ReleaseResourceOutput, *config.Configuration,
	]{
		SchemaVersion: 1,
		Validate: func(_ context.Context, input ReleaseResource, c *config.Configuration) error {
			_, err := input.prepare(c, nil, nil)
			return err
		},
		Equality: []runtime.InputEqualityRule[ReleaseResource]{
			runtime.EqualBy(runtime.InputField(func(r *ReleaseResource) **string {
				return &r.Description
			}), func(_, _ *string) bool { return true }),
		},
		StableID: func(_ ReleaseResource, output *ReleaseResourceOutput) (string, error) {
			if err := releaseIdentity(output); err != nil {
				return "", err
			}
			encoded, err := json.Marshal([]string{
				output.Server, output.Namespace, output.Name, output.HelmDriver,
			})
			return string(encoded), err
		},
		Replace: runtime.Replacement[
			ReleaseResource, *ReleaseResourceOutput, *config.Configuration,
		]{
			Fields: []runtime.AnyInputField[ReleaseResource]{
				runtime.InputField(func(r *ReleaseResource) *string { return &r.Name }),
				runtime.InputField(func(r *ReleaseResource) **string { return &r.Namespace }),
			},
			ConfigurationFields: []runtime.AnyConfigurationField[*config.Configuration]{
				runtime.ConfigurationField(func(c *config.Configuration) **string {
					return &c.HelmDriver
				}),
				runtime.ConfigurationField(func(c *config.Configuration) **string {
					return &c.Namespace
				}),
				runtime.ConfigurationField(func(c *config.Configuration) **string {
					return &c.Kubernetes.Server
				}),
				runtime.ConfigurationField(func(c *config.Configuration) **string {
					return &c.Kubernetes.Kubeconfig
				}),
				runtime.ConfigurationField(func(c *config.Configuration) **string {
					return &c.Kubernetes.CurrentContext
				}),
				runtime.ConfigurationField(func(c *config.Configuration) **string {
					return &c.Kubernetes.Namespace
				}),
			},
		},
	}
}
