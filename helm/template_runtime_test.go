package helm

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudboss/unobin/pkg/check"
	"github.com/cloudboss/unobin/pkg/encrypters"
	"github.com/cloudboss/unobin/pkg/lang"
	"github.com/cloudboss/unobin/pkg/runtime"
	"github.com/cloudboss/unobin/pkg/sdk/state"
	"github.com/cloudboss/unobin/pkg/state/local"
	"github.com/stretchr/testify/require"
)

type templateReadCounter struct {
	runtime.DataSourceRegistration
	reads int
}

func (c *templateReadCounter) Read(ctx context.Context, receiver, config any) (any, error) {
	c.reads++
	return c.DataSourceRegistration.Read(ctx, receiver, config)
}

type templateSeed struct {
	Name    string
	Kind    *string
	Chart   string
	Message string
}

func (s *templateSeed) Run(_ context.Context, _ any) (any, error) {
	return map[string]any{
		"resolved-name": s.Name, "resolved-kind": derefTemplateKind(s.Kind),
		"resolved-chart": s.Chart, "resolved-message": s.Message,
	}, nil
}

func templateExecutor(
	t *testing.T, fixture string,
) (*runtime.Executor, *templateReadCounter, *local.Store) {
	t.Helper()
	settings := t.TempDir()
	t.Setenv("KUBECONFIG", filepath.Join(settings, "missing-kubeconfig"))
	t.Setenv("HELM_NAMESPACE", "default")
	t.Setenv("HELM_DRIVER", "secret")
	t.Setenv("HELM_BURST_LIMIT", "100")
	t.Setenv("HELM_QPS", "0")
	t.Setenv("HELM_REGISTRY_CONFIG", filepath.Join(settings, "registry.json"))
	t.Setenv("HELM_REPOSITORY_CONFIG", filepath.Join(settings, "repositories.yaml"))
	t.Setenv("HELM_REPOSITORY_CACHE", filepath.Join(settings, "repository"))
	lib := templateLibrary(t)
	input := *lib.Schema.DataSources["template"]
	input.EvaluatedInputs = input.Inputs
	schema := *lib.Schema
	schema.DataSources = map[string]*runtime.TypeSchema{"template": &input}
	lib.Schema = &schema
	lib.Constraints = map[string][]lang.ConstraintSpec{"data-source.template": input.Constraints}
	lib.Defaults = map[string][]lang.DefaultSpec{"data-source.template": input.Defaults}
	counter := &templateReadCounter{DataSourceRegistration: lib.DataSources["template"]}
	lib.DataSources["template"] = counter
	libs := map[string]*runtime.Library{
		"helm": lib,
		"test": {Actions: map[string]runtime.ActionRegistration{
			"seed": runtime.MakeAction[templateSeed, any, any](),
		}},
	}
	body := templateBody(t, "testdata/ub/"+fixture+".ub")
	store, err := local.NewStore(t.TempDir(), "template", "test", encrypters.Noop{})
	require.NoError(t, err)
	chart, err := filepath.Abs("../internal/helm/testdata/charts/template")
	require.NoError(t, err)
	return &runtime.Executor{
		DAG: runtime.BuildSyntaxDAG(body, libs), SyntaxSource: &body, Libraries: libs,
		Store: store, Factory: state.FactoryInfo{Name: "template", Version: "v1"},
		Inputs: map[string]any{
			"chart": chart, "name": "example", "kind": "string", "message": "secret-message-canary",
		},
	}, counter, store
}

func templateSavedPlan(t *testing.T, exec *runtime.Executor) *runtime.PlanFile {
	t.Helper()
	plan, err := exec.Plan(t.Context())
	require.NoError(t, err)
	encoded, err := runtime.EncodePlan(plan)
	require.NoError(t, err)
	decoded, err := runtime.DecodePlan(encoded)
	require.NoError(t, err)
	return decoded
}

func TestTemplateRuntimePlanAndSavedApply(t *testing.T) {
	exec, counter, store := templateExecutor(t, "template-evaluated")
	plan := templateSavedPlan(t, exec)
	require.Equal(t, 1, counter.reads)
	_, err := exec.ApplyPlan(t.Context(), plan)
	require.NoError(t, err)
	require.Equal(t, 2, counter.reads)
	snapshot, err := store.Current(t.Context())
	require.NoError(t, err)
	entry := snapshot.Find("data-source.rendered")
	require.NotNil(t, entry)
	require.Equal(t, []any{map[string]any{"name": "message", "value": "secret-message-canary"}},
		entry.Inputs["set-wo"])
	require.Contains(t, entry.Outputs["manifest"], "secret-message-canary")
	require.ElementsMatch(t, []string{"manifest", "manifests", "notes"},
		exec.Libraries["helm"].Schema.DataSources["template"].SensitiveOutputs)
	require.Contains(t, exec.Libraries["helm"].Schema.DataSources["template"].SensitiveInputs,
		"values")
	counter.reads = 0
	plan = templateSavedPlan(t, exec)
	for _, step := range plan.Steps {
		if step.Address == "data-source.rendered" {
			require.Equal(t, runtime.DecisionRead, step.Decision)
		}
	}
	_, err = exec.ApplyPlan(t.Context(), plan)
	require.NoError(t, err)
	require.Equal(t, 2, counter.reads)
	for _, invalid := range []struct{ field, value string }{
		{"name", "INVALID"}, {"name", ""}, {"name", strings.Repeat("a", 54)},
		{"kind", "invalid"}, {"kind", ""},
	} {
		before := exec.Inputs[invalid.field]
		exec.Inputs[invalid.field] = invalid.value
		counter.reads = 0
		_, err := exec.Plan(t.Context())
		require.ErrorContains(t, err, "data-source.rendered: schema: constraints[")
		require.Zero(t, counter.reads)
		exec.Inputs[invalid.field] = before
	}
	for _, invalid := range []struct{ field, value string }{
		{"name", "INVALID"}, {"kind", "invalid"},
	} {
		plan := templateSavedPlan(t, exec)
		before := exec.Inputs[invalid.field]
		exec.Inputs[invalid.field] = invalid.value
		plan.Inputs[invalid.field] = invalid.value
		counter.reads = 0
		_, err := exec.ApplyPlan(t.Context(), plan)
		require.ErrorContains(t, err, "data-source.rendered: schema: constraints[")
		require.Zero(t, counter.reads)
		exec.Inputs[invalid.field] = before
	}
	snapshot, err = store.Current(t.Context())
	require.NoError(t, err)
	snapshot.Find("data-source.rendered").Inputs["name"] = "INVALID"
	snapshot.Find("data-source.rendered").Inputs["chart"] = "removed-historical-chart"
	historicalRevision, err := store.Write(t.Context(), snapshot)
	require.NoError(t, err)
	require.NoError(t, store.SetCurrent(t.Context(), historicalRevision))
	counter.reads = 0
	exec.Destroy = true
	exec.Inputs["name"] = "INVALID"
	plan = templateSavedPlan(t, exec)
	_, err = exec.ApplyPlan(t.Context(), plan)
	require.NoError(t, err)
	require.Zero(t, counter.reads)
	snapshot, err = store.Current(t.Context())
	require.NoError(t, err)
	require.Nil(t, snapshot.Find("data-source.rendered"))
}

func TestTemplateRuntimeDeferredConstraints(t *testing.T) {
	for _, input := range []struct{ name, kind string }{
		{"example", "auto"}, {"INVALID", "auto"}, {"example", "invalid"},
	} {
		t.Run(input.name+"/"+input.kind, func(t *testing.T) {
			exec, counter, _ := templateExecutor(t, "template-deferred")
			exec.Inputs["name"], exec.Inputs["kind"] = input.name, input.kind
			plan := templateSavedPlan(t, exec)
			require.Zero(t, counter.reads)
			for _, step := range plan.Steps {
				if step.Address == "data-source.rendered" {
					require.Equal(t, map[string][]string{
						"chart": {"action.seed.resolved-chart"},
						"name":  {"action.seed.resolved-name"},
						"set":   {"action.seed.resolved-kind", "action.seed.resolved-message"},
					}, step.UnresolvedInputs)
				}
			}
			_, err := exec.ApplyPlan(t.Context(), plan)
			if input.name == "example" && input.kind == "auto" {
				require.NoError(t, err)
				require.Equal(t, 1, counter.reads)
			} else {
				require.ErrorContains(t, err, "data-source.rendered: schema: constraints[")
				require.Zero(t, counter.reads)
			}
		})
	}
}

func TestTemplateRuntimeChangedChartRequiresNewPlan(t *testing.T) {
	exec, counter, _ := templateExecutor(t, "template-evaluated")
	chart := t.TempDir()
	require.NoError(t, os.CopyFS(chart, os.DirFS("../internal/helm/testdata/charts/template")))
	exec.Inputs["chart"] = chart
	plan := templateSavedPlan(t, exec)
	path := filepath.Join(chart, "templates/main.yaml")
	body, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path,
		[]byte(strings.ReplaceAll(string(body), "install:", "secret-change-canary:")), 0o600))
	_, err = exec.ApplyPlan(t.Context(), plan)
	require.ErrorContains(t, err, "plan")
	require.NotContains(t, err.Error(), "secret-message-canary")
	require.NotContains(t, err.Error(), "secret-change-canary")
	require.Equal(t, 2, counter.reads)
	plan = templateSavedPlan(t, exec)
	for _, step := range plan.Steps {
		if step.Address == "data-source.rendered" {
			require.Contains(t, step.ObservedOutputs["manifest"], "secret-change-canary:")
		}
	}
	_, err = exec.ApplyPlan(t.Context(), plan)
	require.NoError(t, err)
}

func derefTemplateKind(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

func TestTemplateSensitiveInputs(t *testing.T) {
	input := templateLibrary(t).Schema.DataSources["template"]
	require.ElementsMatch(t, []string{
		"repository-password", "values", "set-sensitive", "set-wo",
	}, input.SensitiveInputs)
}

func TestTemplateRuntimeStructuralInputs(t *testing.T) {
	for _, input := range []struct {
		field string
		value any
	}{
		{"name", nil}, {"name", true}, {"chart", nil}, {"chart", true},
	} {
		t.Run(input.field+"/"+fmt.Sprint(input.value), func(t *testing.T) {
			exec, counter, _ := templateExecutor(t, "template-evaluated")
			exec.Inputs[input.field] = input.value
			_, err := exec.Plan(t.Context())
			require.ErrorContains(t, err, input.field)
			require.Zero(t, counter.reads)
		})
	}
	exec, counter, _ := templateExecutor(t, "template-evaluated")
	exec.Inputs["kind"] = nil
	plan := templateSavedPlan(t, exec)
	_, err := exec.ApplyPlan(t.Context(), plan)
	require.NoError(t, err)
	require.Equal(t, 2, counter.reads)
	require.Equal(t, map[string]bool{"result": true},
		runtime.RootSensitiveOutputs(*exec.SyntaxSource, exec.Libraries, exec.DAG))
}

func TestTemplateRuntimeProtectedRenderErrors(t *testing.T) {
	exec, counter, _ := templateExecutor(t, "template-evaluated")
	chart, err := filepath.Abs("../internal/helm/testdata/charts/template-failure")
	require.NoError(t, err)
	exec.Inputs["chart"] = chart
	_, err = exec.Plan(t.Context())
	require.ErrorContains(t, err, "render Helm template:")
	require.ErrorContains(t, err, "[REDACTED]")
	require.NotContains(t, err.Error(), "secret-message-canary")
	require.Equal(t, 1, counter.reads)
}

func TestTemplateRuntimeOutputSensitivity(t *testing.T) {
	exec, counter, store := templateExecutor(t, "template-sensitivity")
	checker := check.NewSyntax(*exec.SyntaxSource, exec.Libraries, nil, "")
	require.Empty(t, checker.References(nil).Messages())
	require.Empty(t, checker.LiteralConstraints().Messages())
	chart, err := filepath.Abs("../internal/helm/testdata/charts/template-rich")
	require.NoError(t, err)
	exec.Inputs["chart"] = chart
	crd, err := os.ReadFile(filepath.Join(chart, "crds/widgets.yaml"))
	require.NoError(t, err)
	require.Contains(t, string(crd), "{{ .Release.Name }}")
	manifest := "---\n# Source: rich/templates/main.yaml\n" +
		"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: original\n"
	outputs := map[string]any{
		"crds": []any{string(crd)}, "manifest": manifest,
		"manifests": map[string]any{"templates/main.yaml": manifest}, "notes": "parent original\n",
	}
	sensitive := []string{"manifest", "manifests", "notes"}
	plan := templateSavedPlan(t, exec)
	require.Equal(t, 1, counter.reads)
	for _, step := range plan.Steps {
		if step.Address == "data-source.rendered" {
			require.ElementsMatch(t, sensitive, step.SensitiveOutputs)
			require.Equal(t, outputs, step.ObservedOutputs)
		}
	}
	_, err = exec.ApplyPlan(t.Context(), plan)
	require.NoError(t, err)
	require.Equal(t, 2, counter.reads)
	snapshot, err := store.Current(t.Context())
	require.NoError(t, err)
	require.Equal(t, outputs, snapshot.Outputs)
	entry := snapshot.Find("data-source.rendered")
	require.NotNil(t, entry)
	require.Equal(t, outputs, entry.Outputs)
	require.ElementsMatch(t, sensitive, entry.SensitiveOutputs)
	require.Equal(t, map[string]bool{"manifest": true, "manifests": true, "notes": true},
		runtime.RootSensitiveOutputs(*exec.SyntaxSource, exec.Libraries, exec.DAG))
}
