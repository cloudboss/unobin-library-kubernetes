package helm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/kube"
	"helm.sh/helm/v3/pkg/kube/fake"
	"helm.sh/helm/v3/pkg/postrender"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"

	config "github.com/cloudboss/unobin-library-kubernetes/config/helm"
	kubernetes "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
)

func TestReleaseMissingIdentity(t *testing.T) {
	r := &ReleaseResource{Chart: "missing", Name: "example"}
	_, err := r.Read(t.Context(), nil, releasePrior{})
	require.ErrorContains(t, err, "missing Helm release identity")
}

func TestReleaseActionOptions(t *testing.T) {
	c := &action.Configuration{}
	p := &preparedRelease{configuration: c, client: &Client{Namespace: "saved"}}
	r := &ReleaseResource{Name: "example"}
	install := action.NewInstall(c)
	install.ReleaseName, install.Namespace = "example", "saved"
	install.SubNotes, install.Wait, install.Timeout = true, true, 300*time.Second
	require.Equal(t, install, p.install(r))
	upgrade := action.NewUpgrade(c)
	upgrade.Namespace, upgrade.SubNotes, upgrade.Wait = "saved", true, true
	upgrade.Timeout = 300 * time.Second
	upgrade.MaxHistory = 0
	require.Equal(t, upgrade, p.upgrade(r))
	uninstall := action.NewUninstall(c)
	uninstall.Wait, uninstall.Timeout = true, 300*time.Second
	require.Equal(t, uninstall, r.uninstall(c))
	r.CreateNamespace, r.DisableWebhooks, r.DisableOpenapiValidation = new(true), new(true), new(true)
	r.SkipCrds, r.RenderSubchartNotes, r.TakeOwnership = new(true), new(false), new(true)
	r.Wait, r.WaitForJobs, r.Timeout = new(false), new(true), new(int64(-1))
	r.ForceUpdate, r.ResetValues, r.RecreatePods = new(true), new(true), new(true)
	r.MaxHistory, r.Description = new(int64(-1)), new("description")
	install.CreateNamespace, install.DisableHooks, install.DisableOpenAPIValidation = true, true, true
	install.SkipCRDs, install.SubNotes, install.TakeOwnership = true, false, true
	install.Wait, install.WaitForJobs, install.Timeout = false, true, -time.Second
	install.Description = "description"
	require.Equal(t, install, p.install(r))
	upgrade.DisableHooks, upgrade.DisableOpenAPIValidation = true, true
	upgrade.SkipCRDs, upgrade.SubNotes, upgrade.TakeOwnership = true, false, true
	upgrade.Wait, upgrade.WaitForJobs, upgrade.Timeout = false, true, -time.Second
	upgrade.Description = "description"
	upgrade.Force, upgrade.ResetValues, upgrade.Recreate = true, true, true
	upgrade.MaxHistory = -1
	require.Equal(t, upgrade, p.upgrade(r))
	uninstall.Wait, uninstall.DisableHooks, uninstall.Timeout = false, true, -time.Second
	require.Equal(t, uninstall, r.uninstall(c))
	r.Timeout = new(int64(0))
	require.Zero(t, p.install(r).Timeout)
	require.Zero(t, p.upgrade(r).Timeout)
	require.Zero(t, r.uninstall(c).Timeout)
}

func TestReleaseValuesAndCloaking(t *testing.T) {
	r := &ReleaseResource{
		Values: new([]string{
			"", "nested: {first: old, second: kept}\nscalar: [old]\nnullable: value",
			"nested: {first: new}\nscalar: replaced\nnullable: null",
		}),
		Set: new([]SetValue{
			{Name: "nested.first", Value: new("set")}, {Name: "empty"},
			{Name: "boolean", Value: new("true")}, {Name: "integer", Value: new("42")},
			{Name: "string", Value: new("42"), Type: new("string")},
			{Name: `escaped\.key`, Value: new("escaped")},
			{Name: "literal.key", Value: new("{a: [one, two]}"), Type: new("literal")},
		}),
		SetList: new([]ReleaseSetListValue{{Name: "list", Value: []string{"a,b", "c"}}}),
		SetSensitive: new([]SensitiveSetValue{
			{Name: "nested.first", Value: "private-secret"},
			{Name: "private.literal", Value: "{a: [secret]}", Type: new("literal")},
		}),
	}
	values, err := r.values()
	require.NoError(t, err)
	want := map[string]any{
		"nested": map[string]any{"first": "private-secret", "second": "kept"},
		"scalar": "replaced", "nullable": nil, "empty": "", "boolean": true, "integer": int64(42),
		"string": "42", "escaped.key": "escaped", "list": []any{"a", "b", "c"},
		"literal.key":     map[string]any{"a": []any{"one", "two"}},
		"private.literal": map[string]any{"a": []any{"secret"}},
	}
	require.Equal(t, want, values)
	current := &release.Release{
		Name: "example", Namespace: "saved", Version: 7, Config: values,
		Chart: &chart.Chart{Metadata: &chart.Metadata{Name: "chart", Version: "1.2.3"}},
		Info:  &release.Info{Status: release.StatusDeployed, Notes: "private notes"},
	}
	r.Version = new("v1.2.3")
	output, err := r.output(current, "server", "secret")
	require.NoError(t, err)
	require.Equal(t, "v1.2.3", output.Version)
	require.Equal(t, int64(7), output.Metadata.Revision)
	var metadata map[string]any
	require.NoError(t, json.Unmarshal([]byte(output.Metadata.Values), &metadata))
	want["nested"].(map[string]any)["first"] = "(sensitive value)"
	want["private.literal"] = "(sensitive value)"
	want["integer"] = float64(42)
	require.Equal(t, want, metadata)
	require.Equal(t, "private-secret", values["nested"].(map[string]any)["first"])
	require.Equal(t, map[string]any{"a": []any{"secret"}}, values["private.literal"])
}

type releaseKube struct {
	fake.PrintingKubeClient
	waitError error
	entered   chan struct{}
	finish    chan struct{}
	calls     []string
}

func (k *releaseKube) Wait(resources kube.ResourceList, timeout time.Duration) error {
	k.calls = append(k.calls, "wait")
	if k.entered != nil {
		close(k.entered)
		<-k.finish
	}
	return k.waitError
}

func (k *releaseKube) WaitWithJobs(resources kube.ResourceList, timeout time.Duration) error {
	k.calls = append(k.calls, "jobs")
	if k.entered != nil {
		close(k.entered)
		<-k.finish
	}
	return k.waitError
}

func (k *releaseKube) WaitForDelete(resources kube.ResourceList, timeout time.Duration) error {
	k.calls = append(k.calls, "delete-wait")
	return k.waitError
}

func releasePreparedTest(t *testing.T) (*ReleaseResource, *preparedRelease, *releaseKube) {
	t.Helper()
	r := &ReleaseResource{Chart: "testdata/charts/release-empty", Name: "example"}
	p, err := r.prepare(&config.Configuration{Kubernetes: &kubernetes.Configuration{
		Server: new("http://127.0.0.1:1"),
	}}, nil, nil)
	require.NoError(t, err)
	kube := &releaseKube{PrintingKubeClient: fake.PrintingKubeClient{Out: io.Discard}}
	p.configuration.KubeClient = kube
	p.configuration.Capabilities = chartutil.DefaultCapabilities.Copy()
	p.configuration.Releases = storage.Init(driver.NewMemory())
	return r, p, kube
}

func TestReleaseSynchronousOperationsAndFailures(t *testing.T) {
	helmEnvironment(t)
	r, p, kube := releasePreparedTest(t)
	kube.entered, kube.finish = make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := p.create(r)
		done <- err
	}()
	<-kube.entered
	select {
	case err := <-done:
		t.Fatalf("install returned before Helm completed its wait: %v", err)
	default:
	}
	close(kube.finish)
	require.NoError(t, <-done)
	require.Equal(t, []string{"wait"}, kube.calls)
	for _, operation := range []string{"install", "upgrade", "uninstall"} {
		t.Run(operation, func(t *testing.T) {
			r, p, kube := releasePreparedTest(t)
			original := errors.New("private-operation-cause")
			var saved *ReleaseResourceOutput
			if operation != "install" {
				var err error
				saved, err = p.create(r)
				require.NoError(t, err)
				kube.calls = nil
			}
			kube.waitError = original
			var err error
			var output *ReleaseResourceOutput
			switch operation {
			case "install":
				output, err = p.create(r)
			case "upgrade":
				output, err = p.update(r, saved)
			case "uninstall":
				err = uninstallRelease(p.configuration, saved.Name, *r)
			}
			require.Error(t, err)
			require.Nil(t, output)
			require.ErrorContains(t, err, "private-operation-cause")
			require.NotContains(t, err.Error(), "before retry failed")
			require.NotNil(t, errors.Unwrap(err))
			if operation != "uninstall" {
				require.ErrorIs(t, err, original)
				require.Equal(t, []string{"wait"}, kube.calls)
				current, err := p.configuration.Releases.Last("example")
				require.NoError(t, err)
				require.Equal(t, release.StatusFailed, current.Info.Status)
			} else {
				require.Equal(t, []string{"delete-wait"}, kube.calls)
			}
		})
	}
}

func TestReleaseSynchronousJobWait(t *testing.T) {
	helmEnvironment(t)
	for _, operation := range []string{"install", "upgrade"} {
		for _, fail := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/failure=%t", operation, fail), func(t *testing.T) {
				r, p, kube := releasePreparedTest(t)
				var saved *ReleaseResourceOutput
				if operation == "upgrade" {
					var err error
					saved, err = p.create(r)
					require.NoError(t, err)
					kube.calls = nil
				}
				r.Wait, r.WaitForJobs = new(true), new(true)
				original := errors.New("private-job-wait-cause")
				if fail {
					kube.waitError = original
				}
				kube.entered, kube.finish = make(chan struct{}), make(chan struct{})
				done := make(chan struct{})
				var output *ReleaseResourceOutput
				var err error
				go func() {
					defer close(done)
					if operation == "install" {
						output, err = p.create(r)
					} else {
						output, err = p.update(r, saved)
					}
				}()
				<-kube.entered
				select {
				case <-done:
					t.Fatal("operation returned before Helm completed its Jobs wait")
				default:
				}
				close(kube.finish)
				<-done
				require.Equal(t, []string{"jobs"}, kube.calls)
				if fail {
					require.Nil(t, output)
					require.ErrorIs(t, err, original)
					require.ErrorContains(t, err, original.Error())
				} else {
					require.NoError(t, err)
					require.Equal(t, "example", output.Name)
				}
				current, readErr := p.configuration.Releases.Last(r.Name)
				require.NoError(t, readErr)
				status := release.StatusDeployed
				if fail {
					status = release.StatusFailed
				}
				require.Equal(t, status, current.Info.Status)
			})
		}
	}
}

func TestReleaseUpgradeValueDefaults(t *testing.T) {
	helmEnvironment(t)
	for _, mode := range []struct {
		name     string
		reset    bool
		override *[]string
		want     map[string]any
	}{
		{"ordinary empty", false, nil, map[string]any{"message": "old"}},
		{"reset", true, nil, map[string]any{}},
		{"ordinary nonempty", false, new([]string{"other: new"}), map[string]any{"other": "new"}},
	} {
		t.Run(mode.name, func(t *testing.T) {
			r, p, _ := releasePreparedTest(t)
			p.values = map[string]any{"message": "old"}
			saved, err := p.create(r)
			require.NoError(t, err)
			r.ResetValues, r.Values = &mode.reset, mode.override
			p.values, err = r.values()
			require.NoError(t, err)
			require.False(t, p.upgrade(r).ReuseValues)
			require.Equal(t, CoalescingOptions{ResetValues: mode.reset}, r.coalescingOptions(nil))
			_, err = p.update(r, saved)
			require.NoError(t, err)
			current, err := p.configuration.Releases.Last(r.Name)
			require.NoError(t, err)
			require.Equal(t, mode.want, current.Config)
		})
	}
}

func TestReleasePreparationAndNormalRenderErrors(t *testing.T) {
	helmEnvironment(t)
	c := &config.Configuration{Kubernetes: &kubernetes.Configuration{
		Server: new("http://127.0.0.1:1"),
	}}
	for _, input := range []ReleaseResource{
		{Chart: "missing-chart", Name: "example"},
		{Chart: "testdata/charts/library", Name: "example"},
		{Chart: "testdata/charts/umbrella", Name: "example"},
		{Chart: "testdata/charts/release-empty", Name: "example", Version: new("v9.9.9")},
		{Chart: "testdata/charts/release-empty", Name: "example", Verify: new(true)},
		{Chart: "testdata/charts/release-empty", Name: "example",
			Postrender: &Postrender{BinaryPath: "missing-executable"}},
		{Chart: "testdata/charts/release-empty", Name: "example",
			SetSensitive: new([]SensitiveSetValue{{Name: "broken[", Value: "private-value"}})},
	} {
		p, err := input.prepare(c, nil, nil)
		require.Error(t, err)
		require.Nil(t, p)
		require.NotContains(t, err.Error(), "private-")
	}
	for _, name := range []string{"template-failure", "template-schema"} {
		t.Run(name, func(t *testing.T) {
			r, p, kube := releasePreparedTest(t)
			r.Chart = "testdata/charts/" + name
			r.Values = new([]string{"message: private-render-canary"})
			prepared, err := r.prepare(c, nil, nil)
			require.NoError(t, err)
			prepared.configuration = p.configuration
			output, err := prepared.create(r)
			require.Error(t, err)
			require.Nil(t, output)
			require.NotContains(t, err.Error(), "private-render-canary")
			require.Empty(t, kube.calls)
			_, err = p.configuration.Releases.Last(r.Name)
			require.ErrorIs(t, err, driver.ErrReleaseNotFound)
		})
	}
}

func TestReleaseConsumerCoalescingModes(t *testing.T) {
	helmEnvironment(t)
	logs := coalescingLogs(t)
	r, p, kube := releasePreparedTest(t)
	saved, err := p.create(r)
	require.NoError(t, err)
	current, err := p.configuration.Releases.Last(r.Name)
	require.NoError(t, err)
	current.Config["table"] = "historical-secret-canary"
	c := &config.Configuration{Kubernetes: &kubernetes.Configuration{Server: &saved.Server}}
	_, err = r.prepare(c, saved, current)
	require.ErrorContains(t, err, "prepare Helm coalescing: incompatible Helm table operands")
	r.ResetValues = new(true)
	_, err = r.prepare(c, saved, current)
	require.NoError(t, err)
	r.ResetValues = nil
	_, err = r.prepare(c, nil, nil)
	require.NoError(t, err, "replacement install does not use historical Config")
	r.Values = new([]string{"message: new"})
	_, err = r.prepare(c, saved, current)
	require.NoError(t, err, "nonempty overrides do not merge historical Config")
	r.Values = nil
	p.values = map[string]any{}
	kube.calls = nil
	backend := p.configuration.Releases.Driver
	_, err = p.update(r, saved)
	require.ErrorContains(t, errors.Unwrap(err),
		"prepare Helm coalescing: incompatible Helm table operands")
	require.Empty(t, kube.calls)
	history, err := backend.Query(map[string]string{"name": r.Name, "owner": "helm"})
	require.NoError(t, err)
	require.Equal(t, []*release.Release{current}, history)
	require.NotContains(t, logs.String(), "secret-canary")
}

func TestReleaseCompleteSavedIdentity(t *testing.T) {
	r := &ReleaseResource{Chart: "missing", Name: "example"}
	for _, field := range []string{"server", "namespace", "name", "helm-driver"} {
		t.Run(field, func(t *testing.T) {
			saved := &ReleaseResourceOutput{
				Server: "http://127.0.0.1:1", Namespace: "default", Name: "example", HelmDriver: "secret",
			}
			switch field {
			case "server":
				saved.Server = ""
			case "namespace":
				saved.Namespace = ""
			case "name":
				saved.Name = ""
			case "helm-driver":
				saved.HelmDriver = "memory"
			}
			p := releasePrior{Inputs: *r, Outputs: saved}
			_, err := r.Read(t.Context(), nil, p)
			require.ErrorContains(t, err, "missing Helm release identity")
			_, err = r.Update(t.Context(), nil, p)
			require.ErrorContains(t, err, "missing Helm release identity")
			require.ErrorContains(t, r.Delete(t.Context(), nil, p), "missing Helm release identity")
			_, err = r.ResourceDefinition().StableID(*r, saved)
			require.Error(t, err)
		})
	}
	first := &ReleaseResourceOutput{
		Server: "server/a", Namespace: "b", Name: "c", HelmDriver: "secret",
	}
	second := &ReleaseResourceOutput{
		Server: "server", Namespace: "a/b", Name: "c", HelmDriver: "secret",
	}
	a, err := r.ResourceDefinition().StableID(*r, first)
	require.NoError(t, err)
	b, err := r.ResourceDefinition().StableID(*r, second)
	require.NoError(t, err)
	require.NotEqual(t, a, b)
}

func TestReleaseRetainsPreparedPostrenderer(t *testing.T) {
	helmEnvironment(t)
	path := filepath.Join(t.TempDir(), "renderer")
	data, err := os.ReadFile("testdata/postrender/arguments")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0o700))
	r := ReleaseResource{
		Chart: "testdata/charts/release-empty", Name: "example",
		Postrender: &Postrender{BinaryPath: path, Args: new([]string{"first", "second"})},
	}
	p, err := r.prepare(&config.Configuration{Kubernetes: &kubernetes.Configuration{
		Server: new("http://127.0.0.1:1"),
	}}, nil, nil)
	require.NoError(t, err)
	require.NoError(t, os.Remove(path))
	for _, renderer := range []postrender.PostRenderer{
		p.install(&r).PostRenderer, p.upgrade(&r).PostRenderer,
	} {
		require.NotNil(t, renderer, "missing executable must not silently disable postrendering")
		_, err := renderer.Run(bytes.NewBufferString("private-manifest"))
		require.Error(t, err)
		require.NotContains(t, err.Error(), "private-manifest")
	}
}

func TestReleaseSemVerVersionConstraint(t *testing.T) {
	helmEnvironment(t)
	c := &config.Configuration{Kubernetes: &kubernetes.Configuration{
		Server: new("http://127.0.0.1:1"),
	}}
	for _, constraint := range []string{"1.2.3", "v1.2.3", "^1.0.0", "~1.2", ">=1.0.0, <2.0.0"} {
		r := ReleaseResource{
			Chart: "testdata/charts/release-empty", Name: "example", Version: new(constraint),
		}
		p, err := r.prepare(c, nil, nil)
		require.NoError(t, err, constraint)
		require.NotNil(t, p)
	}
	for _, constraint := range []string{"^2.0.0", ">=1.3.0", "not-semver"} {
		r := ReleaseResource{
			Chart: "testdata/charts/release-empty", Name: "example", Version: new(constraint),
		}
		p, err := r.prepare(c, nil, nil)
		require.ErrorContains(t, err, "version")
		require.Nil(t, p)
	}
}

func TestReleaseValidateOfflineWithoutKubeconfigOrDiskMutation(t *testing.T) {
	helmEnvironment(t)
	badConfig := filepath.Join(t.TempDir(), "broken.yaml")
	require.NoError(t, os.WriteFile(badConfig, []byte("apiVersion: [\n"), 0600))
	t.Setenv("KUBECONFIG", badConfig)
	r := ReleaseResource{
		Chart: "testdata/charts/release-empty", Name: "example", Namespace: new("app"),
	}
	err := (&r).ResourceDefinition().Validate(t.Context(), r, nil)
	require.NoError(t, err)

	depChart := dependencyChart(t, "file://../missing-dep")
	rDep := ReleaseResource{
		Chart: depChart, Name: "example", Namespace: new("app"), DependencyUpdate: new(true),
	}
	err = (&rDep).ResourceDefinition().Validate(t.Context(), rDep, nil)
	require.NoError(t, err)
	require.NoFileExists(t, filepath.Join(depChart, "Chart.lock"))
	require.NoDirExists(t, filepath.Join(depChart, "charts"))
}

func TestReleaseDeleteAllowsFailedAndBlocksPending(t *testing.T) {
	helmEnvironment(t)
	for _, status := range []release.Status{
		release.StatusFailed, release.StatusUninstalled, release.StatusSuperseded,
	} {
		t.Run("allow/"+string(status), func(t *testing.T) {
			r, p, _ := releasePreparedTest(t)
			saved, err := p.create(r)
			require.NoError(t, err)
			current, err := p.configuration.Releases.Last(r.Name)
			require.NoError(t, err)
			current.Info.Status = status
			require.NoError(t, p.configuration.Releases.Update(current))
			got, err := deletableRelease(p.configuration, saved)
			require.NoError(t, err)
			require.NotNil(t, got)
			require.NoError(t, uninstallRelease(p.configuration, saved.Name, *r))
		})
	}
	for _, status := range []release.Status{
		release.StatusPendingInstall, release.StatusPendingUpgrade,
		release.StatusPendingRollback, release.StatusUninstalling,
	} {
		t.Run("block/"+string(status), func(t *testing.T) {
			r, p, _ := releasePreparedTest(t)
			saved, err := p.create(r)
			require.NoError(t, err)
			current, err := p.configuration.Releases.Last(r.Name)
			require.NoError(t, err)
			current.Info.Status = status
			require.NoError(t, p.configuration.Releases.Update(current))
			got, err := deletableRelease(p.configuration, saved)
			require.ErrorContains(t, err, "manual resolution is required")
			require.Nil(t, got)
		})
	}
}
