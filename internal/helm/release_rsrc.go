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

// ReleaseResource installs, upgrades, and uninstalls one Helm release.
type ReleaseResource struct {
	// Chart sets the local path, archive, URL, repository chart name, or OCI reference.
	Chart string
	// Name sets the Helm release name (1 to 53 lowercase DNS characters).
	Name string
	// Namespace sets the target Kubernetes namespace for the release.
	Namespace *string
	// Repository sets the chart repository URL, OCI prefix, or configured repository name.
	Repository *string
	// Version sets an exact chart version or SemVer constraint.
	Version *string
	// Devel includes pre-release chart versions when Version is omitted.
	Devel *bool
	// RepositoryCAFile sets the CA bundle path for chart repository TLS verification.
	RepositoryCAFile *string
	// RepositoryCertFile sets the client certificate path for chart repository TLS.
	RepositoryCertFile *string
	// RepositoryKeyFile sets the client private key path for chart repository TLS.
	RepositoryKeyFile *string
	// RepositoryUsername sets the username for chart repository authentication.
	RepositoryUsername *string
	// RepositoryPassword sets the password for chart repository authentication.
	RepositoryPassword *string `ub:",sensitive"`
	// PassCredentials forwards repository credentials to all redirect domains when true.
	PassCredentials *bool
	// Verify checks chart provenance signatures before loading when true.
	Verify *bool
	// Keyring sets the GPG keyring path used when Verify is true.
	Keyring *string
	// DependencyUpdate updates missing chart directory dependencies before loading.
	DependencyUpdate *bool
	// PlainHTTP allows plain HTTP connections for OCI registries when true.
	PlainHTTP *bool
	// InsecureSkipTLSVerify disables TLS certificate checks for chart repositories and OCI.
	InsecureSkipTLSVerify *bool
	// Values provides ordered YAML value documents merged before set overrides.
	Values *[]string `ub:",sensitive"`
	// Set applies ordered value overrides after Values.
	Set *[]SetValue
	// SetList applies ordered list value overrides after Set.
	SetList *[]ReleaseSetListValue
	// SetSensitive applies ordered sensitive value overrides after SetList.
	SetSensitive *[]SensitiveSetValue `ub:",sensitive"`
	// CreateNamespace creates the release namespace on install when true.
	CreateNamespace *bool
	// DisableOpenapiValidation skips Kubernetes OpenAPI schema validation when true.
	DisableOpenapiValidation *bool
	// DisableWebhooks disables Helm hook execution when true.
	DisableWebhooks *bool
	// SkipCrds omits chart CRDs during installation when true.
	SkipCrds *bool
	// RenderSubchartNotes includes subchart notes in release metadata when true.
	RenderSubchartNotes *bool
	// TakeOwnership allows Helm to adopt existing matching Kubernetes objects when true.
	TakeOwnership *bool
	// Wait waits for created and updated Kubernetes objects to become ready.
	Wait *bool
	// WaitForJobs waits for Kubernetes Jobs to complete when Wait is true.
	WaitForJobs *bool
	// Timeout sets the operation timeout in seconds.
	Timeout *int64
	// ForceUpdate forces object replacement during Helm upgrades when true.
	ForceUpdate *bool
	// ResetValues resets stored release values to chart defaults on upgrade when true.
	ResetValues *bool
	// RecreatePods restarts matching Pods during Helm upgrades when true.
	RecreatePods *bool
	// MaxHistory sets the maximum number of retained release revisions (0 means unlimited).
	MaxHistory *int64
	// Description sets the Helm release description on install and upgrade.
	Description *string
	// Postrender configures an external executable to transform rendered manifests.
	Postrender *Postrender
}

// ReleaseSetListValue overrides one release chart value path with a list of strings.
type ReleaseSetListValue struct {
	// Name sets the Helm value path.
	Name string
	// Value sets the ordered list items.
	Value []string
}

// ReleaseResourceOutput contains saved release identity and managed metadata.
type ReleaseResourceOutput struct {
	// Server is the Kubernetes API server URL used for the release.
	Server string
	// Namespace is the Kubernetes namespace storing the release.
	Namespace string
	// Name is the Helm release name.
	Name string
	// HelmDriver is the Helm storage backend: secret or configmap.
	HelmDriver string
	// ID is the release name identifier.
	ID string
	// Version is the deployed chart version.
	Version string
	// Status is the latest managed Helm release status.
	Status string
	// HistoryFingerprint is a digest of stored chart content and effective values for drift checks.
	HistoryFingerprint string `ub:",sensitive"`
	// Metadata holds release metadata. It is marked sensitive because Notes and Values can
	// hold secrets.
	Metadata ReleaseMetadata `ub:",sensitive"`
}

// ReleaseMetadata describes the latest managed Helm release revision.
type ReleaseMetadata struct {
	// Name is the Helm release name.
	Name string
	// Namespace is the Kubernetes namespace of the release.
	Namespace string
	// Chart is the deployed chart name.
	Chart string
	// Version is the deployed chart version.
	Version string
	// AppVersion is the chart metadata appVersion value.
	AppVersion string
	// Revision is the Helm release revision number.
	Revision int64
	// FirstDeployed is the Unix timestamp of the first release deployment.
	FirstDeployed int64
	// LastDeployed is the Unix timestamp of the latest release deployment.
	LastDeployed int64
	// Notes contains rendered release notes from the chart.
	Notes string
	// Values contains JSON-encoded release values with set-sensitive paths cloaked.
	Values string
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
