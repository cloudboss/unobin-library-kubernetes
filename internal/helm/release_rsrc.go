package helm

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/cloudboss/unobin/pkg/constraint"
	"github.com/cloudboss/unobin/pkg/defaults"
	"github.com/cloudboss/unobin/pkg/runtime"
	"helm.sh/helm/v3/pkg/action"

	config "github.com/cloudboss/unobin-library-kubernetes/config/helm"
)

type ReleaseResource struct {
	Chart                    string
	Name                     string
	Namespace                *string
	Repository               *string
	Version                  *string
	Devel                    *bool
	RepositoryCAFile         *string
	RepositoryCertFile       *string
	RepositoryKeyFile        *string
	RepositoryUsername       *string
	RepositoryPassword       *string `ub:",sensitive"`
	PassCredentials          *bool
	Verify                   *bool
	Keyring                  *string
	DependencyUpdate         *bool
	PlainHTTP                *bool
	InsecureSkipTLSVerify    *bool
	Values                   *[]string `ub:",sensitive"`
	Set                      *[]SetValue
	SetList                  *[]ReleaseSetListValue
	SetSensitive             *[]SensitiveSetValue `ub:",sensitive"`
	CreateNamespace          *bool
	DisableOpenapiValidation *bool
	DisableWebhooks          *bool
	SkipCrds                 *bool
	RenderSubchartNotes      *bool
	TakeOwnership            *bool
	Wait                     *bool
	WaitForJobs              *bool
	Timeout                  *int64
	ForceUpdate              *bool
	ResetValues              *bool
	RecreatePods             *bool
	MaxHistory               *int64
	Description              *string
	Postrender               *Postrender
}

type ReleaseSetListValue struct {
	Name  string
	Value []string
}

type ReleaseResourceOutput struct {
	Server             string
	Namespace          string
	Name               string
	HelmDriver         string
	ID                 string
	Version            string
	Status             string
	HistoryFingerprint string          `ub:",sensitive"`
	Metadata           ReleaseMetadata `ub:",sensitive"`
}

type ReleaseMetadata struct {
	Name          string
	Namespace     string
	Chart         string
	Version       string
	AppVersion    string
	Revision      int64
	FirstDeployed int64
	LastDeployed  int64
	Notes         string
	Values        string
}

type releasePrior = runtime.Prior[
	ReleaseResource, *ReleaseResourceOutput, *config.Configuration,
]

func (r *ReleaseResource) Create(
	_ context.Context, c *config.Configuration,
) (*ReleaseResourceOutput, error) {
	prepared, err := r.prepare(c, nil, nil)
	if err != nil {
		return nil, err
	}
	return prepared.create(r)
}

func (r *ReleaseResource) Read(
	_ context.Context, c *config.Configuration, p releasePrior,
) (*ReleaseResourceOutput, error) {
	if err := releaseIdentity(p.Outputs); err != nil {
		return nil, err
	}
	_, configuration, _, err := releaseClient(c, p.Outputs, "")
	if err != nil {
		return nil, err
	}
	current, err := deployedRelease(configuration, p.Outputs)
	if err != nil {
		return nil, err
	}
	fingerprint, err := HistoryValuesFingerprint(current)
	if err != nil {
		return nil, err
	}
	result := *p.Outputs
	result.HistoryFingerprint = fingerprint
	return &result, nil
}

func (r *ReleaseResource) Update(
	_ context.Context, c *config.Configuration, p releasePrior,
) (*ReleaseResourceOutput, error) {
	if err := releaseIdentity(p.Outputs); err != nil {
		return nil, err
	}
	if r.Name != p.Inputs.Name || !reflect.DeepEqual(r.Namespace, p.Inputs.Namespace) {
		return nil, fmt.Errorf("helm release addressing changed; replacement is required")
	}
	client, configuration, server, err := releaseClient(c, p.Outputs, "")
	if err != nil {
		return nil, err
	}
	current, err := deployedRelease(configuration, p.Outputs)
	if err != nil {
		return nil, err
	}
	prepared, err := r.prepareWithClient(c, client, configuration, server, current)
	if err != nil {
		return nil, err
	}
	return prepared.update(r, p.Outputs)
}

func (r *ReleaseResource) Delete(
	_ context.Context, c *config.Configuration, p releasePrior,
) error {
	if err := releaseIdentity(p.Outputs); err != nil {
		return err
	}
	_, configuration, _, err := releaseClient(c, p.Outputs, "")
	if err != nil {
		return err
	}
	_, err = deletableRelease(configuration, p.Outputs)
	if errors.Is(err, runtime.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return uninstallRelease(configuration, p.Outputs.Name, p.Inputs)
}

func uninstallRelease(
	configuration *action.Configuration, name string, input ReleaseResource,
) error {
	uninstall := input.uninstall(configuration)
	response, err := uninstall.Run(name)
	if err != nil {
		if response != nil && response.Info != "" {
			err = fmt.Errorf("%w; %s", err, response.Info)
		}
		return redactError(
			"uninstall Helm release (inspect and resolve failure before retry)",
			err, sensitiveSetValues(deref(input.SetSensitive))...,
		)
	}
	return nil
}

func (r ReleaseResource) Constraints() []constraint.Constraint {
	return []constraint.Constraint{
		constraint.Must(
			constraint.MinItems(r.Name, 1),
			constraint.MaxItems(r.Name, 53),
			constraint.IsMatch(r.Name,
				`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`),
		),
		constraint.ForEach(r.Set, func(entry SetValue) []constraint.Constraint {
			return []constraint.Constraint{
				constraint.When(constraint.Present(entry.Type)).Require(
					constraint.OneOf(entry.Type, "auto", "string", "literal"),
				),
			}
		}),
		constraint.ForEach(r.SetSensitive, func(entry SensitiveSetValue) []constraint.Constraint {
			return []constraint.Constraint{
				constraint.When(constraint.Present(entry.Type)).Require(
					constraint.OneOf(entry.Type, "auto", "string", "literal"),
				),
			}
		}),
		constraint.When(constraint.Present(r.Timeout)).Require(constraint.AtLeast(r.Timeout, 1)),
		constraint.When(constraint.Present(r.MaxHistory)).Require(
			constraint.AtLeast(r.MaxHistory, 0),
		),
	}
}

func (r ReleaseResource) Defaults() []defaults.Default {
	return []defaults.Default{
		defaults.NullableValue(r.Wait, true),
		defaults.NullableValue(r.WaitForJobs, false),
		defaults.NullableValue(r.Timeout, int64(300)),
		defaults.NullableValue(r.RenderSubchartNotes, true),
		defaults.NullableValue(r.CreateNamespace, false),
		defaults.NullableValue(r.SkipCrds, false),
		defaults.NullableValue(r.DisableWebhooks, false),
		defaults.NullableValue(r.DisableOpenapiValidation, false),
		defaults.NullableValue(r.ForceUpdate, false),
		defaults.NullableValue(r.ResetValues, false),
		defaults.NullableValue(r.RecreatePods, false),
		defaults.NullableValue(r.MaxHistory, int64(0)),
		defaults.NullableValue(r.TakeOwnership, false),
	}
}
