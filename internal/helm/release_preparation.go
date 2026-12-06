package helm

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/cloudboss/unobin/pkg/runtime"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/postrender"
	"helm.sh/helm/v3/pkg/registry"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"

	config "github.com/cloudboss/unobin-library-kubernetes/config/helm"
	kubernetes "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
)

type preparedRelease struct {
	client        *Client
	configuration *action.Configuration
	server        string
	chart         *chart.Chart
	values        map[string]any
	postrender    postrender.PostRenderer
	secrets       []string
}

func releaseClient(
	c *config.Configuration, saved *ReleaseResourceOutput, namespace string,
) (*Client, *action.Configuration, string, error) {
	current := config.Configuration{}
	if c != nil {
		current = *c
	}
	if saved != nil {
		if err := releaseIdentity(saved); err != nil {
			return nil, nil, "", err
		}
		kube := kubernetes.Configuration{}
		if current.Kubernetes != nil {
			kube = *current.Kubernetes
		}
		kube.Server = &saved.Server
		current.Kubernetes = &kube
		current.HelmDriver = &saved.HelmDriver
		namespace = saved.Namespace
	}
	secrets := clientSecrets(&current)
	client, err := NewClient(&current, namespace)
	if err != nil {
		return nil, nil, "", redactError("prepare Helm release client", err, secrets...)
	}
	resolved, err := client.Getter.ToRESTConfig()
	if err != nil {
		return nil, nil, "", redactError("resolve Helm release target", err, secrets...)
	}
	configuration, err := client.ActionConfiguration()
	if err != nil {
		return nil, nil, "", redactError("prepare Helm release actions", err, secrets...)
	}
	return client, configuration, resolved.Host, nil
}

func releaseIdentity(saved *ReleaseResourceOutput) error {
	if saved == nil || saved.Server == "" || saved.Namespace == "" || saved.Name == "" ||
		(saved.HelmDriver != "secret" && saved.HelmDriver != "configmap") {
		return fmt.Errorf("missing Helm release identity in prior state")
	}
	return nil
}

func latestRelease(
	configuration *action.Configuration, saved *ReleaseResourceOutput,
) (*release.Release, error) {
	current, err := configuration.Releases.Last(saved.Name)
	if errors.Is(err, driver.ErrReleaseNotFound) {
		return nil, runtime.ErrNotFound
	}
	if err != nil {
		return nil, redactError("read Helm release history", err)
	}
	if current == nil || current.Name != saved.Name || current.Namespace != saved.Namespace ||
		current.Info == nil {
		return nil, fmt.Errorf("helm release history does not match saved identity")
	}
	return current, nil
}

func deployedRelease(
	configuration *action.Configuration, saved *ReleaseResourceOutput,
) (*release.Release, error) {
	current, err := latestRelease(configuration, saved)
	if err != nil {
		return nil, err
	}
	if current.Info.Status != release.StatusDeployed {
		return nil, fmt.Errorf("latest Helm release status is %s; manual resolution is required",
			current.Info.Status)
	}
	return current, nil
}

func deletableRelease(
	configuration *action.Configuration, saved *ReleaseResourceOutput,
) (*release.Release, error) {
	current, err := latestRelease(configuration, saved)
	if err != nil {
		return nil, err
	}
	if current.Info.Status.IsPending() || current.Info.Status == release.StatusUninstalling {
		return nil, fmt.Errorf("latest Helm release status is %s; manual resolution is required",
			current.Info.Status)
	}
	return current, nil
}

func chartVersionMatches(requested, actual string) bool {
	requested = strings.TrimSpace(requested)
	if requested == "" {
		return true
	}
	if strings.TrimPrefix(requested, "v") == strings.TrimPrefix(actual, "v") {
		return true
	}
	return chartutil.IsCompatibleRange(requested, actual)
}

func (r *ReleaseResource) chartOptions() ChartOptions {
	return ChartOptions{
		Chart: r.Chart, Repository: r.Repository, Version: r.Version, Devel: r.Devel,
		RepositoryCAFile: r.RepositoryCAFile, RepositoryCertFile: r.RepositoryCertFile,
		RepositoryKeyFile: r.RepositoryKeyFile, RepositoryUsername: r.RepositoryUsername,
		RepositoryPassword: r.RepositoryPassword, PassCredentials: r.PassCredentials,
		Verify: r.Verify, Keyring: r.Keyring, DependencyUpdate: r.DependencyUpdate,
		PlainHTTP: r.PlainHTTP, InsecureSkipTLSVerify: r.InsecureSkipTLSVerify,
	}
}

func (r *ReleaseResource) validate(c *config.Configuration) error {
	values, err := r.values()
	if err != nil {
		return err
	}
	if r.Postrender != nil && r.Postrender.BinaryPath != "" {
		if _, err := PreparePostRenderer(r.Postrender.BinaryPath, deref(r.Postrender.Args)); err != nil {
			return err
		}
	}
	namespace := deref(r.Namespace)
	if namespace == "" {
		namespace = "default"
	}
	client, err := NewClient(c, namespace)
	if err != nil {
		return redactError("prepare Helm release client", err, clientSecrets(c)...)
	}
	chartOptions := r.chartOptions()
	if deref(chartOptions.DependencyUpdate) {
		return r.validateWithDependencyUpdate(client, chartOptions, values)
	}
	loaded, _, err := PrepareChart(client, &action.Configuration{}, chartOptions)
	if err != nil {
		return err
	}
	if !chartVersionMatches(deref(r.Version), loaded.Metadata.Version) {
		return fmt.Errorf("requested Helm chart version does not match loaded chart version")
	}
	_, err = PrepareCoalescing(loaded, values, r.coalescingOptions(nil))
	return err
}

func (r *ReleaseResource) validateWithDependencyUpdate(
	client *Client, chartOptions ChartOptions, values map[string]any,
) error {
	secrets := chartSecrets(chartOptions)
	name, pathOptions := chartRequest(chartOptions)
	if unsupportedSource(name) || unsupportedSource(pathOptions.RepoURL) {
		return fmt.Errorf(
			"unsupported Helm chart source scheme; use local paths, HTTP(S), or OCI",
		)
	}
	configuration := &action.Configuration{}
	if registry.IsOCI(name) {
		registryClient, closeRegistry, err := chartRegistry(client, chartOptions)
		if err != nil {
			return redactError("prepare Helm chart registry", err, secrets...)
		}
		defer closeRegistry()
		configuration.RegistryClient = registryClient
	}
	chartPath, err := locateChart(client, configuration, name, pathOptions)
	if err != nil {
		return redactError("acquire Helm chart", err, secrets...)
	}
	loaded, err := loader.Load(chartPath)
	if err != nil {
		return redactError("load Helm chart", err, secrets...)
	}
	if err := action.CheckDependencies(loaded, loaded.Metadata.Dependencies); err != nil {
		info, statErr := os.Stat(chartPath)
		if statErr != nil || !info.IsDir() {
			return fmt.Errorf("helm dependency-update requires a chart directory")
		}
		for _, dependency := range loaded.Metadata.Dependencies {
			if strings.HasPrefix(dependency.Repository, "file://") ||
				strings.HasPrefix(dependency.Repository, "alias:") {
				continue
			}
			if unsupportedSource(dependency.Repository) {
				return fmt.Errorf("unsupported Helm dependency source scheme")
			}
		}
		if loaded.Metadata.Type != "" && loaded.Metadata.Type != "application" {
			return fmt.Errorf("helm chart must be an application chart")
		}
		if !chartVersionMatches(deref(r.Version), loaded.Metadata.Version) {
			return fmt.Errorf("requested Helm chart version does not match loaded chart version")
		}
		return nil
	}
	if loaded.Metadata.Type != "" && loaded.Metadata.Type != "application" {
		return fmt.Errorf("helm chart must be an application chart")
	}
	if !chartVersionMatches(deref(r.Version), loaded.Metadata.Version) {
		return fmt.Errorf("requested Helm chart version does not match loaded chart version")
	}
	_, err = PrepareCoalescing(loaded, values, r.coalescingOptions(nil))
	return err
}

func (r *ReleaseResource) prepare(
	c *config.Configuration, saved *ReleaseResourceOutput, current *release.Release,
) (*preparedRelease, error) {
	client, configuration, server, err := releaseClient(c, saved, deref(r.Namespace))
	if err != nil {
		return nil, err
	}
	return r.prepareWithClient(c, client, configuration, server, current)
}

func (r *ReleaseResource) prepareWithClient(
	c *config.Configuration, client *Client, configuration *action.Configuration,
	server string, current *release.Release,
) (*preparedRelease, error) {
	chartOptions := r.chartOptions()
	loaded, _, err := PrepareChart(client, configuration, chartOptions)
	if err != nil {
		return nil, err
	}
	if !chartVersionMatches(deref(r.Version), loaded.Metadata.Version) {
		return nil, fmt.Errorf("requested Helm chart version does not match loaded chart version")
	}
	values, err := r.values()
	if err != nil {
		return nil, err
	}
	prepared, err := PrepareCoalescing(loaded, values, r.coalescingOptions(current))
	if err != nil {
		return nil, err
	}
	result := &preparedRelease{
		client: client, configuration: configuration, server: server,
		chart: prepared.Chart, values: prepared.Values,
		secrets: appendSecrets(
			clientSecrets(c), chartSecrets(chartOptions),
			yamlValuesSecrets(deref(r.Values)...), sensitiveSetValues(deref(r.SetSensitive)),
		),
	}
	if r.Postrender != nil && r.Postrender.BinaryPath != "" {
		result.postrender, err = PreparePostRenderer(r.Postrender.BinaryPath, deref(r.Postrender.Args))
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (r *ReleaseResource) values() (map[string]any, error) {
	options := ValuesOptions{
		Set: deref(r.Set), SetSensitive: deref(r.SetSensitive),
	}
	for _, value := range deref(r.Values) {
		options.Values = append(options.Values, new(value))
	}
	for _, entry := range deref(r.SetList) {
		value := SetListValue{Name: new(entry.Name), Value: []*string{}}
		for _, item := range entry.Value {
			value.Value = append(value.Value, new(item))
		}
		options.SetList = append(options.SetList, value)
	}
	return PrepareValues(options)
}

func (r *ReleaseResource) coalescingOptions(current *release.Release) CoalescingOptions {
	return CoalescingOptions{
		Current: current, ResetValues: deref(r.ResetValues),
	}
}

func (r *ReleaseResource) timeout() time.Duration {
	return time.Duration(releaseDefault(r.Timeout, int64(300))) * time.Second
}

func releaseDefault[T any](value *T, fallback T) T {
	set(&fallback, value)
	return fallback
}

func (p *preparedRelease) install(r *ReleaseResource) *action.Install {
	i := action.NewInstall(p.configuration)
	i.ReleaseName, i.Namespace = r.Name, p.client.Namespace
	i.CreateNamespace = deref(r.CreateNamespace)
	i.DisableHooks = deref(r.DisableWebhooks)
	i.DisableOpenAPIValidation = deref(r.DisableOpenapiValidation)
	i.SkipCRDs = deref(r.SkipCrds)
	i.SubNotes = releaseDefault(r.RenderSubchartNotes, true)
	i.TakeOwnership = deref(r.TakeOwnership)
	i.Wait = releaseDefault(r.Wait, true)
	i.WaitForJobs = deref(r.WaitForJobs)
	i.Timeout = r.timeout()
	i.Description = deref(r.Description)
	i.PostRenderer = p.postrender
	return i
}

func (p *preparedRelease) upgrade(r *ReleaseResource) *action.Upgrade {
	u := action.NewUpgrade(p.configuration)
	u.Namespace = p.client.Namespace
	u.DisableHooks = deref(r.DisableWebhooks)
	u.DisableOpenAPIValidation = deref(r.DisableOpenapiValidation)
	u.SkipCRDs = deref(r.SkipCrds)
	u.SubNotes = releaseDefault(r.RenderSubchartNotes, true)
	u.TakeOwnership = deref(r.TakeOwnership)
	u.Wait = releaseDefault(r.Wait, true)
	u.WaitForJobs = deref(r.WaitForJobs)
	u.Timeout = r.timeout()
	u.Description = deref(r.Description)
	u.Force = deref(r.ForceUpdate)
	u.ResetValues = deref(r.ResetValues)
	u.Recreate = deref(r.RecreatePods)
	u.MaxHistory = int(deref(r.MaxHistory))
	u.PostRenderer = p.postrender
	return u
}

func (r *ReleaseResource) uninstall(configuration *action.Configuration) *action.Uninstall {
	u := action.NewUninstall(configuration)
	u.Wait = releaseDefault(r.Wait, true)
	u.DisableHooks = deref(r.DisableWebhooks)
	u.Timeout = r.timeout()
	return u
}

func (p *preparedRelease) create(r *ReleaseResource) (*ReleaseResourceOutput, error) {
	installed, err := p.install(r).Run(p.chart, p.values)
	if err != nil {
		return nil, redactError(
			"install Helm release (inspect and resolve remaining history or objects before retry)",
			err, p.secrets...,
		)
	}
	return r.output(installed, p.server, p.client.Driver)
}

func (p *preparedRelease) update(
	r *ReleaseResource, saved *ReleaseResourceOutput,
) (*ReleaseResourceOutput, error) {
	guard, err := GuardUpgradeCoalescing(
		p.configuration.Releases.Driver, saved.Name, p.chart, p.values, r.coalescingOptions(nil),
	)
	if err != nil {
		return nil, err
	}
	p.configuration.Releases.Driver = guard
	updated, err := p.upgrade(r).Run(saved.Name, p.chart, p.values)
	if err != nil {
		return nil, redactError(
			"upgrade Helm release (inspect and resolve failure before retry)", err, p.secrets...,
		)
	}
	return r.output(updated, saved.Server, saved.HelmDriver)
}
