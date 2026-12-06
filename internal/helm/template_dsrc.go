package helm

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/cloudboss/unobin/pkg/constraint"
	"github.com/cloudboss/unobin/pkg/defaults"
	"github.com/cloudboss/unobin/pkg/runtime"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/releaseutil"

	config "github.com/cloudboss/unobin-library-kubernetes/config/helm"
)

// TemplateDataSource renders a Helm chart locally or with read-only cluster validation.
type TemplateDataSource struct {
	// Chart sets the local path, archive, URL, repository chart name, or OCI reference.
	Chart string
	// Name sets the rendered release name (1 to 53 lowercase DNS characters).
	Name string
	// Namespace sets the release namespace used during template rendering.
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
	Values *[]*string `ub:",sensitive"`
	// Set applies ordered value overrides after Values.
	Set *[]SetValue
	// SetList applies ordered list value overrides after Set.
	SetList *[]SetListValue
	// SetSensitive applies ordered sensitive value overrides after SetList.
	SetSensitive *[]SensitiveSetValue `ub:",sensitive"`
	// SetWO applies final sensitive value overrides after SetSensitive.
	SetWO *[]SensitiveSetValue `ub:",sensitive"`
	// APIVersions sets additional Kubernetes API versions exposed in Capabilities.APIVersions.
	APIVersions *[]string
	// KubeVersion overrides the Kubernetes version exposed in Capabilities.KubeVersion.
	KubeVersion *string
	// Validate enables read-only cluster discovery and object ownership checks when true.
	Validate *bool
	// DisableOpenapiValidation skips OpenAPI validation during cluster validation when true.
	DisableOpenapiValidation *bool
	// DisableWebhooks excludes Helm hook manifests from the rendered output when true.
	DisableWebhooks *bool
	// IncludeCrds includes chart CRD manifests in the rendered Manifest and Manifests outputs.
	IncludeCrds *bool
	// RenderSubchartNotes includes subchart notes in Notes when true.
	RenderSubchartNotes *bool
	// SkipTests excludes Helm test hook manifests from the rendered output when true.
	SkipTests *bool
	// ShowOnly filters rendered manifests to template paths matching these glob patterns.
	ShowOnly *[]*string
	// Postrender configures an external executable to transform rendered manifests.
	Postrender *Postrender
}

// TemplateDataSourceOutput holds rendered Helm manifests, CRDs, and notes.
type TemplateDataSourceOutput struct {
	// Manifest is the concatenated YAML manifest stream for all rendered documents.
	Manifest string `ub:",sensitive"`
	// Manifests groups rendered YAML documents by their chart template source path.
	Manifests map[string]string `ub:",sensitive"`
	// Crds lists raw CRD YAML documents declared in the chart and its subcharts.
	Crds []string
	// Notes contains rendered release notes from the chart.
	Notes string `ub:",sensitive"`
}

var _ runtime.TypedDataSource[
	*TemplateDataSourceOutput, *config.Configuration,
] = (*TemplateDataSource)(nil)

func (d *TemplateDataSource) Read(
	_ context.Context, c *config.Configuration,
) (*TemplateDataSourceOutput, error) {
	chartOptions := ChartOptions{
		Chart: d.Chart, Repository: d.Repository, Version: d.Version, Devel: d.Devel,
		RepositoryCAFile: d.RepositoryCAFile, RepositoryCertFile: d.RepositoryCertFile,
		RepositoryKeyFile: d.RepositoryKeyFile, RepositoryUsername: d.RepositoryUsername,
		RepositoryPassword: d.RepositoryPassword, PassCredentials: d.PassCredentials,
		Verify: d.Verify, Keyring: d.Keyring, DependencyUpdate: d.DependencyUpdate,
		PlainHTTP: d.PlainHTTP, InsecureSkipTLSVerify: d.InsecureSkipTLSVerify,
	}
	valueOptions := ValuesOptions{
		Values: deref(d.Values), Set: deref(d.Set), SetList: deref(d.SetList),
		SetSensitive: deref(d.SetSensitive), SetWO: deref(d.SetWO),
	}
	secrets := appendSecrets(
		clientSecrets(c), chartSecrets(chartOptions), valuesSecrets(valueOptions),
	)
	client, err := NewClient(c, deref(d.Namespace))
	if err != nil {
		return nil, redactError("prepare Helm template client", err, secrets...)
	}
	configuration, err := client.ActionConfiguration()
	if err != nil {
		return nil, redactError("prepare Helm template actions", err, secrets...)
	}
	loaded, _, err := PrepareChart(client, configuration, chartOptions)
	if err != nil {
		return nil, err
	}
	values, err := PrepareValues(valueOptions)
	if err != nil {
		return nil, err
	}
	prepared, err := PrepareCoalescing(loaded, values, CoalescingOptions{})
	if err != nil {
		return nil, err
	}
	install := action.NewInstall(configuration)
	install.ReleaseName = d.Name
	install.Namespace = client.Namespace
	install.DryRun = true
	install.Replace = true
	install.ClientOnly = !deref(d.Validate)
	install.DisableHooks = deref(d.DisableWebhooks)
	install.DisableOpenAPIValidation = deref(d.DisableOpenapiValidation)
	install.SubNotes = deref(d.RenderSubchartNotes)
	install.IncludeCRDs = deref(d.IncludeCrds)
	install.APIVersions = deref(d.APIVersions)
	if version := deref(d.KubeVersion); version != "" {
		install.KubeVersion, err = chartutil.ParseKubeVersion(version)
		if err != nil {
			return nil, redactError("parse Helm Kubernetes version", err, secrets...)
		}
	}
	if d.Postrender != nil && d.Postrender.BinaryPath != "" {
		install.PostRenderer, err = PreparePostRenderer(d.Postrender.BinaryPath, deref(d.Postrender.Args))
		if err != nil {
			return nil, err
		}
	}
	rendered, err := install.Run(prepared.Chart, prepared.Values)
	if err != nil {
		return nil, redactError("render Helm template", err, secrets...)
	}
	result, err := d.templateOutput(rendered)
	if err != nil {
		return nil, err
	}
	for _, crd := range prepared.Chart.CRDObjects() {
		result.Crds = append(result.Crds, string(crd.File.Data))
	}
	return result, nil
}

var templateSource = regexp.MustCompile(`(?m)^# Source: [^/]+/(.+)`)

func (d *TemplateDataSource) templateOutput(
	rendered *release.Release,
) (*TemplateDataSourceOutput, error) {
	var stream strings.Builder
	stream.WriteString(strings.TrimSpace(rendered.Manifest))
	stream.WriteByte('\n')
	if !deref(d.DisableWebhooks) {
		for _, hook := range rendered.Hooks {
			if deref(d.SkipTests) && slices.Contains(hook.Events, release.HookTest) {
				continue
			}
			fmt.Fprintf(&stream, "---\n# Source: %s\n%s\n", hook.Path, hook.Manifest)
		}
	}
	documents := releaseutil.SplitManifests(stream.String())
	keys := make([]string, 0, len(documents))
	for key := range documents {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, compareManifestKeys)
	patterns := make([]string, 0, len(deref(d.ShowOnly)))
	for _, pattern := range deref(d.ShowOnly) {
		if pattern != nil && *pattern != "" {
			normalized := filepath.ToSlash(*pattern)
			if _, err := filepath.Match(normalized, ""); err != nil {
				return nil, fmt.Errorf("invalid helm show-only pattern: %w", err)
			}
			patterns = append(patterns, normalized)
		}
	}
	if len(patterns) > 0 {
		matches := make([]string, 0)
		for _, pattern := range patterns {
			matched := false
			for _, key := range keys {
				name := templateDocumentName(documents[key])
				if name == "" {
					continue
				}
				ok, err := filepath.Match(pattern, name)
				if err != nil {
					return nil, fmt.Errorf("invalid helm show-only pattern: %w", err)
				}
				if ok {
					matches = append(matches, key)
					matched = true
				}
			}
			if !matched {
				return nil, fmt.Errorf("helm show-only pattern did not match a template")
			}
		}
		keys = matches
		slices.SortFunc(keys, compareManifestKeys)
	}
	result := &TemplateDataSourceOutput{
		Manifests: map[string]string{}, Crds: []string{}, Notes: rendered.Info.Notes,
	}
	var manifest strings.Builder
	for _, key := range keys {
		document := "---\n" + strings.TrimSpace(documents[key]) + "\n"
		manifest.WriteString(document)
		name := templateDocumentName(documents[key])
		result.Manifests[name] += document
	}
	result.Manifest = manifest.String()
	return result, nil
}

func compareManifestKeys(a, b string) int {
	ai, aOK := manifestKeyIndex(a)
	bi, bOK := manifestKeyIndex(b)
	if aOK && bOK && ai != bi {
		return cmp.Compare(ai, bi)
	}
	return cmp.Compare(a, b)
}

func manifestKeyIndex(key string) (int, bool) {
	suffix, ok := strings.CutPrefix(key, "manifest-")
	if !ok {
		return 0, false
	}
	index, err := strconv.Atoi(suffix)
	if err != nil {
		return 0, false
	}
	return index, true
}

func templateDocumentName(document string) string {
	if match := templateSource.FindStringSubmatch(document); match != nil {
		return match[1]
	}
	return ""
}

func (d TemplateDataSource) Defaults() []defaults.Default {
	return []defaults.Default{
		defaults.NullableValue(d.Validate, false),
		defaults.NullableValue(d.DisableOpenapiValidation, false),
		defaults.NullableValue(d.DisableWebhooks, false),
		defaults.NullableValue(d.IncludeCrds, false),
		defaults.NullableValue(d.RenderSubchartNotes, false),
		defaults.NullableValue(d.SkipTests, false),
	}
}

func (d TemplateDataSource) Constraints() []constraint.Constraint {
	return []constraint.Constraint{
		constraint.Must(
			constraint.IsMatch(d.Name,
				`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`),
			constraint.MaxItems(d.Name, 53),
		),
		constraint.ForEach(d.Set, func(entry SetValue) []constraint.Constraint {
			return []constraint.Constraint{
				constraint.When(constraint.Present(entry.Type)).Require(
					constraint.OneOf(entry.Type, "auto", "string", "literal"),
				),
			}
		}),
		constraint.ForEach(d.SetSensitive, func(entry SensitiveSetValue) []constraint.Constraint {
			return []constraint.Constraint{
				constraint.When(constraint.Present(entry.Type)).Require(
					constraint.OneOf(entry.Type, "auto", "string", "literal"),
				),
			}
		}),
		constraint.ForEach(d.SetWO, func(entry SensitiveSetValue) []constraint.Constraint {
			return []constraint.Constraint{
				constraint.When(constraint.Present(entry.Type)).Require(
					constraint.OneOf(entry.Type, "auto", "string"),
				),
			}
		}),
	}
}
