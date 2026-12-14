package helm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/cloudboss/unobin/pkg/check"
	"github.com/cloudboss/unobin/pkg/encrypters"
	"github.com/cloudboss/unobin/pkg/lang"
	"github.com/cloudboss/unobin/pkg/runtime"
	"github.com/cloudboss/unobin/pkg/sdk/state"
	"github.com/cloudboss/unobin/pkg/state/local"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/release"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes/scheme"

	config "github.com/cloudboss/unobin-library-kubernetes/config/helm"
	kubernetes "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	internal "github.com/cloudboss/unobin-library-kubernetes/internal/helm"
	"github.com/cloudboss/unobin-library-kubernetes/internal/testutil"
)

type releaseRequest struct {
	Method, Path, Query, Authorization string
}

type releaseBackend struct {
	mu           sync.Mutex
	server       *httptest.Server
	objects      map[string]map[string]any
	requests     []releaseRequest
	failure      int
	purgeFailure bool
}

func newReleaseBackend(t *testing.T) *releaseBackend {
	t.Helper()
	b := &releaseBackend{objects: map[string]map[string]any{}}
	b.server = httptest.NewTLSServer(http.HandlerFunc(b.serve))
	t.Cleanup(b.server.Close)
	return b
}

func (b *releaseBackend) serve(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.requests = append(b.requests, releaseRequest{
		r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"),
	})
	w.Header().Set("Content-Type", "application/json")
	respond := func(value any) { _ = json.NewEncoder(w).Encode(value) }
	status := func(code int, reason string) {
		w.WriteHeader(code)
		respond(map[string]any{
			"apiVersion": "v1", "kind": "Status", "status": "Failure", "reason": reason,
			"code": code, "message": reason,
		})
	}
	if b.failure != 0 {
		status(b.failure, http.StatusText(b.failure))
		return
	}
	switch r.URL.Path {
	case "/version":
		respond(map[string]string{"major": "1", "minor": "35", "gitVersion": "v1.35.1"})
		return
	case "/api":
		respond(map[string]any{"kind": "APIVersions", "versions": []string{"v1"}})
		return
	case "/apis":
		respond(map[string]any{"kind": "APIGroupList", "groups": []any{}})
		return
	case "/api/v1":
		respond(map[string]any{
			"kind": "APIResourceList", "groupVersion": "v1", "resources": []any{
				map[string]any{
					"name": "configmaps", "singularName": "configmap", "namespaced": true,
					"kind": "ConfigMap", "verbs": []string{"get", "list", "create", "delete"},
				},
			},
		})
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 5 || parts[0] != "api" || parts[2] != "namespaces" ||
		(parts[4] != "secrets" && parts[4] != "configmaps") {
		status(http.StatusNotFound, "NotFound")
		return
	}
	collection := "/" + strings.Join(parts[:5], "/")
	kind := "Secret"
	if parts[4] == "configmaps" {
		kind = "ConfigMap"
	}
	key := r.URL.Path
	switch r.Method {
	case http.MethodGet:
		if len(parts) == 5 {
			filter, err := labels.Parse(r.URL.Query().Get("labelSelector"))
			if err != nil {
				status(http.StatusBadRequest, "BadRequest")
				return
			}
			items := []any{}
			keys := make([]string, 0, len(b.objects))
			for path := range b.objects {
				keys = append(keys, path)
			}
			slices.Sort(keys)
			for _, path := range keys {
				item := b.objects[path]
				if !strings.HasPrefix(path, collection+"/") {
					continue
				}
				metadata := item["metadata"].(map[string]any)
				set := labels.Set{}
				if values, ok := metadata["labels"].(map[string]any); ok {
					for name, value := range values {
						set[name] = value.(string)
					}
				}
				if filter.Matches(set) {
					items = append(items, item)
				}
			}
			respond(map[string]any{"apiVersion": "v1", "kind": kind + "List", "items": items})
			return
		}
		item, ok := b.objects[key]
		if !ok {
			status(http.StatusNotFound, "NotFound")
			return
		}
		respond(item)
	case http.MethodPost, http.MethodPut:
		var item map[string]any
		data, err := io.ReadAll(r.Body)
		if err != nil {
			status(http.StatusBadRequest, "BadRequest")
			return
		}
		object, _, err := scheme.Codecs.UniversalDeserializer().Decode(data, nil, nil)
		if err != nil {
			status(http.StatusBadRequest, "BadRequest")
			return
		}
		data, err = json.Marshal(object)
		if err != nil || json.Unmarshal(data, &item) != nil {
			status(http.StatusBadRequest, "BadRequest")
			return
		}
		metadata := item["metadata"].(map[string]any)
		key = collection + "/" + metadata["name"].(string)
		if _, exists := b.objects[key]; exists && r.Method == http.MethodPost {
			status(http.StatusConflict, "AlreadyExists")
			return
		}
		metadata["namespace"] = parts[3]
		item["apiVersion"], item["kind"] = "v1", kind
		b.objects[key] = item
		respond(item)
	case http.MethodDelete:
		if b.purgeFailure && parts[4] == "secrets" {
			status(http.StatusForbidden, "private-purge-cause")
			return
		}
		if _, exists := b.objects[key]; !exists {
			status(http.StatusNotFound, "NotFound")
			return
		}
		delete(b.objects, key)
		respond(map[string]any{"apiVersion": "v1", "kind": "Status", "status": "Success"})
	default:
		status(http.StatusMethodNotAllowed, "MethodNotAllowed")
	}
}

func (b *releaseBackend) takeRequests() []releaseRequest {
	b.mu.Lock()
	defer b.mu.Unlock()
	result := b.requests
	b.requests = nil
	return result
}

func releaseMutations(requests []releaseRequest) []string {
	result := []string{}
	for _, request := range requests {
		if request.Method != http.MethodGet {
			result = append(result, request.Method+" "+request.Path)
		}
	}
	return result
}

type releaseSeed struct {
	Configuration any
	Chart         string
	Name          string
	Kind          *string
}

func (s *releaseSeed) Run(_ context.Context, _ any) (any, error) {
	return map[string]any{
		"resolved-configuration": s.Configuration, "resolved-chart": s.Chart,
		"resolved-name": s.Name, "resolved-kind": derefTemplateKind(s.Kind),
	}, nil
}

func releaseExecutor(
	t *testing.T, fixture string,
) (*runtime.Executor, *releaseBackend, *local.Store) {
	t.Helper()
	b := newReleaseBackend(t)
	directory := t.TempDir()
	kubeconfig := filepath.Join(directory, "kubeconfig")
	data := "apiVersion: v1\nkind: Config\ncurrent-context: test\nclusters:\n" +
		"- name: test\n  cluster:\n    server: " + b.server.URL + "\n" +
		"    insecure-skip-tls-verify: true\ncontexts:\n- name: test\n" +
		"  context:\n    cluster: test\n    user: test\n    namespace: default\n" +
		"users:\n- name: test\n  user: {}\n"
	require.NoError(t, os.WriteFile(kubeconfig, []byte(data), 0o600))
	t.Setenv("KUBECONFIG", kubeconfig)
	t.Setenv("HELM_DRIVER", "secret")
	t.Setenv("HELM_NAMESPACE", "default")
	t.Setenv("HELM_REGISTRY_CONFIG", filepath.Join(directory, "registry.json"))
	t.Setenv("HELM_REPOSITORY_CONFIG", filepath.Join(directory, "repositories.yaml"))
	t.Setenv("HELM_REPOSITORY_CACHE", filepath.Join(directory, "repository"))
	lib := Library()
	lib.Schema = testutil.ReadLibrarySchema(t, ".")
	input := *lib.Schema.Resources["release"]
	input.EvaluatedInputs = input.Inputs
	schema := *lib.Schema
	schema.Resources = map[string]*runtime.TypeSchema{"release": &input}
	lib.Schema = &schema
	lib.Constraints = map[string][]lang.ConstraintSpec{"resource.release": input.Constraints}
	lib.Defaults = map[string][]lang.DefaultSpec{"resource.release": input.Defaults}
	libs := map[string]*runtime.Library{
		"helm": lib,
		"test": {Actions: map[string]runtime.ActionRegistration{
			"seed": runtime.MakeAction[releaseSeed, any, any](),
		}},
	}
	body := templateBody(t, "testdata/ub/"+fixture+".ub")
	store, err := local.NewStore(t.TempDir(), "release", "test", encrypters.Noop{})
	require.NoError(t, err)
	chart, err := filepath.Abs("../internal/helm/testdata/charts/release-empty")
	require.NoError(t, err)
	return &runtime.Executor{
		DAG: runtime.BuildSyntaxDAG(body, libs), SyntaxSource: &body, Libraries: libs,
		Store: store, Factory: state.FactoryInfo{Name: "release", Version: "v1"},
		Inputs: map[string]any{
			"configuration": map[string]any{}, "chart": chart, "name": "example",
			"namespace": nil, "kind": "string", "sensitive-kind": "literal",
			"values": []any{}, "description": nil,
		},
	}, b, store
}

func releaseSavedPlan(t *testing.T, exec *runtime.Executor) *runtime.PlanFile {
	t.Helper()
	plan, err := exec.Plan(t.Context())
	require.NoError(t, err)
	encoded, err := runtime.EncodePlan(plan)
	require.NoError(t, err)
	decoded, err := runtime.DecodePlan(encoded)
	require.NoError(t, err)
	return decoded
}

func releaseStep(t *testing.T, plan *runtime.PlanFile) *runtime.PlanStep {
	t.Helper()
	for index := range plan.Steps {
		if plan.Steps[index].Address == "resource.example" {
			return &plan.Steps[index]
		}
	}
	t.Fatal("release plan step missing")
	return nil
}

func TestReleaseCompiledInputs(t *testing.T) {
	lib := templateLibrary(t)
	paths, err := filepath.Glob("testdata/ub/release-*.ub")
	require.NoError(t, err)
	for _, path := range paths {
		if strings.Contains(path, "evaluated") || strings.Contains(path, "deferred") ||
			strings.Contains(path, "structural") {
			continue
		}
		t.Run(filepath.Base(path), func(t *testing.T) {
			checker := check.NewSyntax(templateBody(t, path),
				map[string]*runtime.Library{"helm": lib}, nil, "")
			messages := append(checker.References(nil).Messages(),
				checker.LiteralConstraints().Messages()...)
			if strings.Contains(path, "invalid-") {
				require.NotEmpty(t, messages)
				if strings.Contains(path, "excluded") {
					for _, field := range []string{
						"atomic", "cleanup-on-fail", "replace", "upgrade-install", "reuse-values",
						"lint", "set-wo", "set-wo-revision", "disable-crd-hooks", "timeouts",
						"manifest", "resources",
					} {
						require.Contains(t, strings.Join(messages, " "), field)
					}
				}
				if strings.Contains(path, "name") || strings.Contains(path, "enum") {
					require.Contains(t, strings.Join(messages, " "), "constraints[")
				}
			} else {
				require.Empty(t, messages)
			}
		})
	}
}

func TestReleaseRuntimeStructuralInputs(t *testing.T) {
	for _, input := range []struct {
		field string
		value any
	}{
		{"name", nil}, {"name", true}, {"chart", nil}, {"chart", true},
		{"set", []any{map[string]any{}}},
		{"set", []any{map[string]any{"name": true}}},
		{"set-list", []any{map[string]any{"name": "key"}}},
		{"set-list", []any{map[string]any{"name": "key", "value": nil}}},
		{"set-list", []any{map[string]any{"name": "key", "value": []any{true}}}},
		{"set-sensitive", []any{map[string]any{"name": "key"}}},
		{"set-sensitive", []any{map[string]any{"name": "key", "value": nil}}},
		{"postrender", map[string]any{}},
	} {
		t.Run(input.field+"/"+fmt.Sprint(input.value), func(t *testing.T) {
			exec, backend, _ := releaseExecutor(t, "release-structural")
			for _, field := range []string{"set", "set-list", "set-sensitive", "postrender"} {
				exec.Inputs[field] = nil
			}
			exec.Inputs[input.field] = input.value
			_, err := exec.Plan(t.Context())
			require.ErrorContains(t, err, input.field)
			require.Empty(t, backend.takeRequests())
		})
	}
	exec, backend, _ := releaseExecutor(t, "release-structural")
	exec.Inputs["set"], exec.Inputs["set-sensitive"] = nil, nil
	exec.Inputs["set-list"] = []any{map[string]any{"name": "empty", "value": []any{}}}
	exec.Inputs["postrender"] = map[string]any{"binary-path": ""}
	_, err := exec.ApplyPlan(t.Context(), releaseSavedPlan(t, exec))
	require.NoError(t, err)
	current, _ := releaseRemote(t, backend)
	require.Equal(t, map[string]any{"empty": []any{""}}, current.Config)
}

func TestReleaseRuntimeLifecycle(t *testing.T) {
	exec, backend, store := releaseExecutor(t, "release-evaluated")
	plan := releaseSavedPlan(t, exec)
	require.Equal(t, runtime.DecisionCreate, releaseStep(t, plan).Decision)
	require.ElementsMatch(t, []string{"repository-password", "set-sensitive", "values"},
		releaseStep(t, plan).SensitiveInputs)
	require.ElementsMatch(t, []string{"history-fingerprint", "metadata"},
		releaseStep(t, plan).SensitiveOutputs)
	require.Equal(t, map[string]bool{"result": true},
		runtime.RootSensitiveOutputs(*exec.SyntaxSource, exec.Libraries, exec.DAG))
	require.Empty(t, releaseMutations(backend.takeRequests()))
	_, err := exec.ApplyPlan(t.Context(), plan)
	require.NoError(t, err)
	require.Equal(t, []string{
		"POST /api/v1/namespaces/default/secrets",
		"PUT /api/v1/namespaces/default/secrets/sh.helm.release.v1.example.v1",
	}, releaseMutations(backend.takeRequests()))
	snapshot, err := store.Current(t.Context())
	require.NoError(t, err)
	entry := snapshot.Find("resource.example")
	require.NotNil(t, entry)
	sensitive := entry.Inputs["set-sensitive"].([]any)[0].(map[string]any)
	require.Equal(t, "secret-canary", sensitive["value"])
	require.ElementsMatch(t, []string{"history-fingerprint", "metadata"}, entry.SensitiveOutputs)
	require.Equal(t, bIdentity(backend), entry.Outputs["server"])
	require.Equal(t, "default", entry.Outputs["namespace"])
	require.Contains(t, entry.Outputs["history-fingerprint"], "effective-v1:")
	require.Equal(t, `{"message":"hello","password":"(sensitive value)"}`,
		entry.Outputs["metadata"].(map[string]any)["values"])
	plan = releaseSavedPlan(t, exec)
	require.Equal(t, runtime.DecisionNoOp, releaseStep(t, plan).Decision)
	_, err = exec.ApplyPlan(t.Context(), plan)
	require.NoError(t, err)
	require.Empty(t, releaseMutations(backend.takeRequests()))
	exec.Inputs["description"] = "changed description"
	plan = releaseSavedPlan(t, exec)
	require.Equal(t, runtime.DecisionNoOp, releaseStep(t, plan).Decision)
	_, err = exec.ApplyPlan(t.Context(), plan)
	require.NoError(t, err)
	exec.Inputs["values"] = []any{"extra: changed"}
	plan = releaseSavedPlan(t, exec)
	require.Equal(t, runtime.DecisionUpdate, releaseStep(t, plan).Decision)
	_, err = exec.ApplyPlan(t.Context(), plan)
	require.NoError(t, err)
	require.Equal(t, []string{
		"POST /api/v1/namespaces/default/secrets",
		"PUT /api/v1/namespaces/default/secrets/sh.helm.release.v1.example.v1",
		"PUT /api/v1/namespaces/default/secrets/sh.helm.release.v1.example.v2",
	}, releaseMutations(backend.takeRequests()))
	exec.Destroy = true
	_, err = exec.ApplyPlan(t.Context(), releaseSavedPlan(t, exec))
	require.NoError(t, err)
	require.Equal(t, []string{
		"PUT /api/v1/namespaces/default/secrets/sh.helm.release.v1.example.v2",
		"DELETE /api/v1/namespaces/default/secrets/sh.helm.release.v1.example.v1",
		"DELETE /api/v1/namespaces/default/secrets/sh.helm.release.v1.example.v2",
	}, releaseMutations(backend.takeRequests()))
}

func bIdentity(backend *releaseBackend) string { return backend.server.URL }

func releaseHistoryConfiguration(backend *releaseBackend) *config.Configuration {
	return &config.Configuration{
		Kubernetes: &kubernetes.Configuration{
			Server: &backend.server.URL, InsecureSkipTLSVerify: new(true),
		},
	}
}

func TestReleaseRuntimeNativeInputs(t *testing.T) {
	exec, backend, store := releaseExecutor(t, "release-evaluated")
	_, err := exec.ApplyPlan(t.Context(), releaseSavedPlan(t, exec))
	require.NoError(t, err)
	backend.takeRequests()
	for _, input := range []struct {
		field string
		value any
	}{
		{"name", ""}, {"name", "INVALID"}, {"name", strings.Repeat("a", 54)},
		{"kind", ""}, {"kind", "invalid"}, {"sensitive-kind", "invalid"},
	} {
		t.Run(input.field+"/"+fmt.Sprint(input.value), func(t *testing.T) {
			original := exec.Inputs[input.field]
			defer func() { exec.Inputs[input.field] = original }()
			exec.Inputs[input.field] = input.value
			_, err := exec.Plan(t.Context())
			require.ErrorContains(t, err, "resource.example: schema: constraints[")
			require.NotContains(t, err.Error(), "secret-canary")
			require.Empty(t, releaseMutations(backend.takeRequests()))
			exec.Inputs[input.field] = original
			plan := releaseSavedPlan(t, exec)
			require.Equal(t, runtime.DecisionNoOp, releaseStep(t, plan).Decision)
			backend.takeRequests()
			exec.Inputs[input.field] = input.value
			plan.Inputs[input.field] = input.value
			_, err = exec.ApplyPlan(t.Context(), plan)
			require.ErrorContains(t, err, "resource.example: schema: constraints[")
			require.Empty(t, releaseMutations(backend.takeRequests()))
		})
	}
	for _, name := range []string{"a", strings.Repeat("a", 53), "valid.release"} {
		exec.Inputs["name"] = name
		plan := releaseSavedPlan(t, exec)
		require.Equal(t, runtime.DecisionReplace, releaseStep(t, plan).Decision)
	}
	exec.Inputs["name"] = "example"
	for _, kind := range []any{nil, "auto", "string", "literal"} {
		exec.Inputs["kind"], exec.Inputs["sensitive-kind"] = kind, kind
		_, err := exec.Plan(t.Context())
		require.NoError(t, err)
	}
	snapshot, err := store.Current(t.Context())
	require.NoError(t, err)
	entry := snapshot.Find("resource.example")
	entry.Inputs["name"], entry.Inputs["chart"] = "INVALID", "missing-historical-chart"
	entry.Inputs["set"] = []any{map[string]any{"name": "key", "type": "invalid"}}
	revision, err := store.Write(t.Context(), snapshot)
	require.NoError(t, err)
	require.NoError(t, store.SetCurrent(t.Context(), revision))
	exec.Inputs["name"] = "INVALID"
	exec.Destroy = true
	_, err = exec.ApplyPlan(t.Context(), releaseSavedPlan(t, exec))
	require.NoError(t, err)
	snapshot, err = store.Current(t.Context())
	require.NoError(t, err)
	require.Nil(t, snapshot.Find("resource.example"))
}

func TestReleaseRuntimeDeferredInputs(t *testing.T) {
	for _, input := range []struct{ name, kind string }{
		{"example", "auto"}, {"INVALID", "auto"}, {"example", "invalid"},
	} {
		t.Run(input.name+"/"+input.kind, func(t *testing.T) {
			exec, backend, _ := releaseExecutor(t, "release-deferred")
			exec.Inputs["name"], exec.Inputs["kind"] = input.name, input.kind
			plan := releaseSavedPlan(t, exec)
			require.NotEmpty(t, releaseStep(t, plan).UnresolvedInputs)
			require.Empty(t, backend.takeRequests())
			_, err := exec.ApplyPlan(t.Context(), plan)
			if input.name != "example" || input.kind != "auto" {
				require.ErrorContains(t, err, "resource.example: schema: constraints[")
				require.Empty(t, releaseMutations(backend.takeRequests()))
				return
			}
			require.NoError(t, err)
			backend.takeRequests()
			exec.Inputs["name"] = "INVALID"
			plan = releaseSavedPlan(t, exec)
			_, err = exec.ApplyPlan(t.Context(), plan)
			require.ErrorContains(t, err, "resource.example: schema: constraints[")
			require.Empty(t, releaseMutations(backend.takeRequests()))
		})
	}
}

func TestReleaseRuntimeOptionalConfiguration(t *testing.T) {
	absent := map[string]any{}
	null := map[string]any{"kubernetes": nil}
	empty := map[string]any{"kubernetes": map[string]any{}}
	token := func(value string) map[string]any {
		return map[string]any{"kubernetes": map[string]any{"token": value}}
	}
	for _, transition := range []struct {
		name          string
		before, after map[string]any
		replace       bool
	}{
		{"absent-token", absent, token("first"), true},
		{"token-absent", token("first"), absent, true},
		{"absent-empty", absent, empty, true},
		{"empty-absent", empty, absent, true},
		{"null-empty", null, empty, true},
		{"empty-null", empty, null, true},
		{"token-null", token("first"), null, true},
		{"null-token", null, token("first"), true},
		{"empty-token", empty, token("first"), false},
		{"token-empty", token("first"), empty, false},
		{"token-rotation", token("first"), token("second"), false},
		{"absent-null", absent, null, false},
		{"null-absent", null, absent, false},
	} {
		t.Run(transition.name, func(t *testing.T) {
			exec, backend, _ := releaseExecutor(t, "release-evaluated")
			exec.Inputs["configuration"] = transition.before
			_, err := exec.ApplyPlan(t.Context(), releaseSavedPlan(t, exec))
			require.NoError(t, err)
			backend.takeRequests()
			exec.Inputs["configuration"] = transition.after
			plan := releaseSavedPlan(t, exec)
			step := releaseStep(t, plan)
			if transition.replace {
				require.Equal(t, runtime.DecisionReplace, step.Decision)
				require.Equal(t, []string{
					"kubernetes.current-context", "kubernetes.kubeconfig",
					"kubernetes.namespace", "kubernetes.server",
				}, step.ReplacementReasons)
			} else {
				require.Equal(t, runtime.DecisionNoOp, step.Decision)
				require.Empty(t, step.ReplacementReasons)
			}
			if value, exists := transition.after["kubernetes"]; exists {
				encoded, err := json.Marshal(step.Configuration.Members["kubernetes"])
				require.NoError(t, err)
				if value == nil {
					require.JSONEq(t, `{"kind":"known","type":"null","value":null}`, string(encoded))
				} else {
					require.Equal(t, state.ProjectionObject,
						step.Configuration.Members["kubernetes"].Kind)
				}
			}
			_, err = exec.ApplyPlan(t.Context(), plan)
			require.NoError(t, err)
			mutations := releaseMutations(backend.takeRequests())
			if transition.replace {
				require.Equal(t, []string{
					"PUT /api/v1/namespaces/default/secrets/sh.helm.release.v1.example.v1",
					"DELETE /api/v1/namespaces/default/secrets/sh.helm.release.v1.example.v1",
					"POST /api/v1/namespaces/default/secrets",
					"PUT /api/v1/namespaces/default/secrets/sh.helm.release.v1.example.v1",
				}, mutations)
			} else {
				require.Empty(t, mutations)
			}
			_, err = exec.Refresh(t.Context())
			require.NoError(t, err)
			plan = releaseSavedPlan(t, exec)
			require.Equal(t, runtime.DecisionNoOp, releaseStep(t, plan).Decision)
		})
	}
}

func TestReleaseRuntimePreparationBeforeReplacement(t *testing.T) {
	for _, failure := range []struct {
		name   string
		change func(*runtime.Executor)
	}{
		{"chart", func(e *runtime.Executor) { e.Inputs["chart"] = "missing-private-chart" }},
		{"yaml", func(e *runtime.Executor) { e.Inputs["values"] = []any{"bad: ["} }},
		{"coalescing", func(e *runtime.Executor) {
			e.Inputs["values"] = []any{"table: secret-conflict-canary"}
		}},
	} {
		t.Run(failure.name, func(t *testing.T) {
			exec, backend, _ := releaseExecutor(t, "release-evaluated")
			_, err := exec.ApplyPlan(t.Context(), releaseSavedPlan(t, exec))
			require.NoError(t, err)
			backend.takeRequests()
			exec.Inputs["namespace"] = "default"
			failure.change(exec)
			plan := releaseSavedPlan(t, exec)
			require.Equal(t, runtime.DecisionReplace, releaseStep(t, plan).Decision)
			_, err = exec.ApplyPlan(t.Context(), plan)
			require.Error(t, err)
			require.NotContains(t, err.Error(), "secret-conflict-canary")
			require.Empty(t, releaseMutations(backend.takeRequests()))
		})
	}
}

func releaseRemote(t *testing.T, backend *releaseBackend) (
	*release.Release, func(*release.Release),
) {
	t.Helper()
	client, err := internal.NewClient(releaseHistoryConfiguration(backend), "default")
	require.NoError(t, err)
	actions, err := client.ActionConfiguration()
	require.NoError(t, err)
	current, err := actions.Releases.Last("example")
	require.NoError(t, err)
	return current, func(current *release.Release) {
		t.Helper()
		require.NoError(t, actions.Releases.Update(current))
	}
}

func TestReleaseRuntimeHistoryDriftAndSavedObservation(t *testing.T) {
	exec, backend, store := releaseExecutor(t, "release-evaluated")
	_, err := exec.ApplyPlan(t.Context(), releaseSavedPlan(t, exec))
	require.NoError(t, err)
	snapshot, err := store.Current(t.Context())
	require.NoError(t, err)
	baseline := snapshot.Find("resource.example").Outputs
	current, save := releaseRemote(t, backend)
	current.Info.Notes, current.Info.Description = "external notes", "external description"
	current.Info.FirstDeployed = current.Info.FirstDeployed.AddDate(0, 0, 1)
	current.Info.LastDeployed = current.Info.LastDeployed.AddDate(0, 0, 1)
	save(current)
	plan := releaseSavedPlan(t, exec)
	require.Equal(t, runtime.DecisionNoOp, releaseStep(t, plan).Decision)
	require.Equal(t, baseline, releaseStep(t, plan).ObservedOutputs)
	backend.takeRequests()
	current.Config["message"] = "external value"
	save(current)
	backend.takeRequests()
	_, err = exec.ApplyPlan(t.Context(), plan)
	require.NoError(t, err)
	require.Empty(t, backend.takeRequests(), "saved NoOp consumes its planned observation")
	plan = releaseSavedPlan(t, exec)
	require.Equal(t, runtime.DecisionUpdate, releaseStep(t, plan).Decision)
	require.NotEqual(t, baseline["history-fingerprint"],
		releaseStep(t, plan).ObservedOutputs["history-fingerprint"])
	_, err = exec.ApplyPlan(t.Context(), plan)
	require.NoError(t, err)
	current, save = releaseRemote(t, backend)
	current.Chart.Templates = append(current.Chart.Templates,
		&chart.File{Name: "templates/comment.yaml", Data: []byte("# external chart change\n")})
	save(current)
	plan = releaseSavedPlan(t, exec)
	require.Equal(t, runtime.DecisionUpdate, releaseStep(t, plan).Decision)
	_, err = exec.Refresh(t.Context())
	require.NoError(t, err)
	plan = releaseSavedPlan(t, exec)
	require.Equal(t, runtime.DecisionNoOp, releaseStep(t, plan).Decision)
	for _, request := range backend.takeRequests() {
		if request.Method == http.MethodGet && request.Path != "/version" &&
			request.Path != "/api" && request.Path != "/apis" && request.Path != "/api/v1" {
			require.Equal(t, "/api/v1/namespaces/default/secrets", request.Path)
		}
	}
}

func TestReleaseRuntimeStatusAndOperationalFailures(t *testing.T) {
	for _, status := range []release.Status{
		release.StatusFailed, release.StatusPendingInstall, release.StatusPendingUpgrade,
		release.StatusPendingRollback, release.StatusUninstalling, release.StatusUninstalled,
		release.StatusUnknown, release.StatusSuperseded,
	} {
		t.Run(string(status), func(t *testing.T) {
			exec, backend, store := releaseExecutor(t, "release-evaluated")
			_, err := exec.ApplyPlan(t.Context(), releaseSavedPlan(t, exec))
			require.NoError(t, err)
			current, save := releaseRemote(t, backend)
			current.Info.Status = status
			save(current)
			backend.takeRequests()
			_, err = exec.Plan(t.Context())
			require.ErrorContains(t, err, "manual resolution is required")
			require.Contains(t, err.Error(), string(status))
			require.Empty(t, releaseMutations(backend.takeRequests()))
			snapshot, err := store.Current(t.Context())
			require.NoError(t, err)
			require.NotNil(t, snapshot.Find("resource.example"))
		})
	}
	for _, code := range []int{http.StatusForbidden, http.StatusUnauthorized} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			exec, backend, store := releaseExecutor(t, "release-evaluated")
			_, err := exec.ApplyPlan(t.Context(), releaseSavedPlan(t, exec))
			require.NoError(t, err)
			backend.takeRequests()
			backend.failure = code
			_, err = exec.Plan(t.Context())
			require.Error(t, err)
			require.Empty(t, releaseMutations(backend.takeRequests()))
			snapshot, err := store.Current(t.Context())
			require.NoError(t, err)
			require.NotNil(t, snapshot.Find("resource.example"))
		})
	}
}

func TestReleaseRuntimeSavedTargetAndCredentials(t *testing.T) {
	exec, backend, store := releaseExecutor(t, "release-evaluated")
	exec.Inputs["configuration"] = map[string]any{
		"kubernetes": map[string]any{"token": "first-token"},
	}
	_, err := exec.ApplyPlan(t.Context(), releaseSavedPlan(t, exec))
	require.NoError(t, err)
	backend.takeRequests()
	other := newReleaseBackend(t)
	kubeconfig := os.Getenv("KUBECONFIG")
	data, err := os.ReadFile(kubeconfig)
	require.NoError(t, err)
	data = []byte(strings.ReplaceAll(string(data), backend.server.URL, other.server.URL))
	require.NoError(t, os.WriteFile(kubeconfig, data, 0o600))
	t.Setenv("HELM_NAMESPACE", "environment-other")
	t.Setenv("HELM_DRIVER", "configmap")
	exec.Inputs["configuration"] = map[string]any{
		"kubernetes": map[string]any{"token": "current-token"},
	}
	plan := releaseSavedPlan(t, exec)
	require.Equal(t, runtime.DecisionNoOp, releaseStep(t, plan).Decision)
	for _, request := range backend.takeRequests() {
		require.Equal(t, "Bearer current-token", request.Authorization)
		require.Equal(t, "/api/v1/namespaces/default/secrets", request.Path)
	}
	require.Empty(t, other.takeRequests())
	_, err = exec.ApplyPlan(t.Context(), plan)
	require.NoError(t, err)
	_, err = exec.Refresh(t.Context())
	require.NoError(t, err)
	exec.Inputs["values"] = []any{"extra: changed"}
	plan = releaseSavedPlan(t, exec)
	require.Equal(t, runtime.DecisionUpdate, releaseStep(t, plan).Decision)
	_, err = exec.ApplyPlan(t.Context(), plan)
	require.NoError(t, err)
	snapshot, err := store.Current(t.Context())
	require.NoError(t, err)
	output := snapshot.Find("resource.example").Outputs
	require.Equal(t, backend.server.URL, output["server"])
	require.Equal(t, "default", output["namespace"])
	require.Equal(t, "secret", output["helm-driver"])
	exec.Destroy = true
	_, err = exec.ApplyPlan(t.Context(), releaseSavedPlan(t, exec))
	require.NoError(t, err)
	require.Empty(t, other.takeRequests())
	for _, request := range backend.takeRequests() {
		require.Equal(t, "Bearer current-token", request.Authorization)
		require.NotContains(t, request.Path, "environment-other")
		require.NotContains(t, request.Path, "configmaps")
	}
}

func TestReleaseRuntimeExplicitAddressingReplacement(t *testing.T) {
	for _, path := range []string{
		"name", "namespace", "helm-driver", "configuration-namespace",
		"kubernetes.server", "kubernetes.kubeconfig", "kubernetes.current-context",
		"kubernetes.namespace",
	} {
		t.Run(path, func(t *testing.T) {
			exec, backend, _ := releaseExecutor(t, "release-evaluated")
			exec.Inputs["configuration"] = map[string]any{"kubernetes": map[string]any{}}
			_, err := exec.ApplyPlan(t.Context(), releaseSavedPlan(t, exec))
			require.NoError(t, err)
			backend.takeRequests()
			configuration := map[string]any{"kubernetes": map[string]any{}}
			reason := path
			switch path {
			case "name":
				exec.Inputs["name"] = "renamed"
			case "namespace":
				exec.Inputs["namespace"] = "default"
			case "helm-driver":
				configuration[path] = "secret"
			case "configuration-namespace":
				configuration["namespace"] = "default"
				reason = "namespace"
			default:
				field := strings.TrimPrefix(path, "kubernetes.")
				value := ""
				switch field {
				case "server":
					value = backend.server.URL
				case "kubeconfig":
					value = os.Getenv("KUBECONFIG")
				case "current-context":
					value = "test"
				case "namespace":
					value = "default"
				}
				configuration["kubernetes"].(map[string]any)[field] = value
			}
			exec.Inputs["configuration"] = configuration
			plan := releaseSavedPlan(t, exec)
			require.Equal(t, runtime.DecisionReplace, releaseStep(t, plan).Decision)
			require.Equal(t, []string{reason}, releaseStep(t, plan).ReplacementReasons)
			_, err = exec.ApplyPlan(t.Context(), plan)
			require.NoError(t, err)
			mutations := releaseMutations(backend.takeRequests())
			require.Equal(t, "PUT /api/v1/namespaces/default/secrets/sh.helm.release.v1.example.v1",
				mutations[0])
			require.Equal(t, "DELETE /api/v1/namespaces/default/secrets/sh.helm.release.v1.example.v1",
				mutations[1])
			require.Equal(t, "POST /api/v1/namespaces/default/secrets", mutations[2])
			plan = releaseSavedPlan(t, exec)
			require.Equal(t, runtime.DecisionNoOp, releaseStep(t, plan).Decision)
		})
	}
}

func TestReleaseRuntimeDeferredConfigurationReplacement(t *testing.T) {
	exec, backend, _ := releaseExecutor(t, "release-deferred")
	_, err := exec.ApplyPlan(t.Context(), releaseSavedPlan(t, exec))
	require.NoError(t, err)
	backend.takeRequests()
	exec.Inputs["configuration"] = map[string]any{"kubernetes": map[string]any{"token": "current"}}
	plan := releaseSavedPlan(t, exec)
	require.Nil(t, releaseStep(t, plan).Configuration)
	require.Equal(t, "library-config.helm", releaseStep(t, plan).DeferredConfig)
	_, err = exec.ApplyPlan(t.Context(), plan)
	require.NoError(t, err)
	require.Equal(t, []string{
		"PUT /api/v1/namespaces/default/secrets/sh.helm.release.v1.example.v1",
		"DELETE /api/v1/namespaces/default/secrets/sh.helm.release.v1.example.v1",
		"POST /api/v1/namespaces/default/secrets",
		"PUT /api/v1/namespaces/default/secrets/sh.helm.release.v1.example.v1",
	}, releaseMutations(backend.takeRequests()))
	_, err = exec.ApplyPlan(t.Context(), releaseSavedPlan(t, exec))
	require.NoError(t, err)
	require.Empty(t, releaseMutations(backend.takeRequests()))
}

func TestReleaseRuntimeAbsenceAndCorruptHistory(t *testing.T) {
	exec, backend, _ := releaseExecutor(t, "release-evaluated")
	_, err := exec.ApplyPlan(t.Context(), releaseSavedPlan(t, exec))
	require.NoError(t, err)
	backend.takeRequests()
	backend.mu.Lock()
	for _, item := range backend.objects {
		item["data"] = map[string]any{"release": "bm90LWEtcmVsZWFzZQ=="}
	}
	backend.mu.Unlock()
	_, err = exec.Plan(t.Context())
	require.ErrorContains(t, err, "read Helm release history:")
	require.Empty(t, releaseMutations(backend.takeRequests()))
	backend.mu.Lock()
	backend.objects = map[string]map[string]any{}
	backend.mu.Unlock()
	plan := releaseSavedPlan(t, exec)
	require.Equal(t, runtime.DecisionCreate, releaseStep(t, plan).Decision)
	exec.Destroy = true
	_, err = exec.ApplyPlan(t.Context(), releaseSavedPlan(t, exec))
	require.NoError(t, err)
	require.Empty(t, releaseMutations(backend.takeRequests()))
}

func TestReleaseRuntimeHistoricalCoalescingConflict(t *testing.T) {
	exec, backend, _ := releaseExecutor(t, "release-evaluated")
	_, err := exec.ApplyPlan(t.Context(), releaseSavedPlan(t, exec))
	require.NoError(t, err)
	current, save := releaseRemote(t, backend)
	current.Config["table"] = "historical-conflict-canary"
	save(current)
	plan := releaseSavedPlan(t, exec)
	require.Equal(t, runtime.DecisionUpdate, releaseStep(t, plan).Decision)
	require.Contains(t, releaseStep(t, plan).ObservedOutputs["history-fingerprint"], "raw-history-v1:")
	_, err = exec.Refresh(t.Context())
	require.NoError(t, err)
	plan = releaseSavedPlan(t, exec)
	require.Equal(t, runtime.DecisionNoOp, releaseStep(t, plan).Decision)
	backend.takeRequests()
	exec.Destroy = true
	_, err = exec.ApplyPlan(t.Context(), releaseSavedPlan(t, exec))
	require.NoError(t, err)
	require.Equal(t, []string{
		"PUT /api/v1/namespaces/default/secrets/sh.helm.release.v1.example.v1",
		"DELETE /api/v1/namespaces/default/secrets/sh.helm.release.v1.example.v1",
	}, releaseMutations(backend.takeRequests()))
}

func TestReleaseDeleteKeepPolicyAndInfo(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("purge-failure=%t", fail), func(t *testing.T) {
			exec, backend, store := releaseExecutor(t, "release-evaluated")
			_, err := exec.ApplyPlan(t.Context(), releaseSavedPlan(t, exec))
			require.NoError(t, err)
			current, save := releaseRemote(t, backend)
			manifest, err := os.ReadFile("testdata/release-keep.yaml")
			require.NoError(t, err)
			current.Manifest = string(manifest)
			save(current)
			backend.mu.Lock()
			for _, name := range []string{"private-kept-object", "ordinary-object"} {
				backend.objects["/api/v1/namespaces/default/configmaps/"+name] = map[string]any{
					"apiVersion": "v1", "kind": "ConfigMap",
					"metadata": map[string]any{"name": name, "namespace": "default"},
				}
			}
			backend.purgeFailure = fail
			backend.mu.Unlock()
			snapshot, err := store.Current(t.Context())
			require.NoError(t, err)
			entry := snapshot.Find("resource.example")
			var input internal.ReleaseResource
			var output internal.ReleaseResourceOutput
			require.NoError(t, runtime.Decode(&input, entry.Inputs))
			require.NoError(t, runtime.Decode(&output, entry.Outputs))
			backend.takeRequests()
			err = input.Delete(t.Context(), releaseHistoryConfiguration(backend), runtime.Prior[
				internal.ReleaseResource, *internal.ReleaseResourceOutput, *config.Configuration,
			]{Inputs: input, Outputs: &output})
			if fail {
				require.ErrorContains(t, err, "uninstall Helm release")
				require.ErrorContains(t, err, "private-purge-cause")
				require.ErrorContains(t, err, "[ConfigMap] private-kept-object")
				require.NotContains(t, err.Error(), "before retry failed")
				cause := errors.Unwrap(err)
				require.ErrorContains(t, cause, "These resources were kept due to the resource policy:")
				require.ErrorContains(t, cause, "[ConfigMap] private-kept-object")
				require.ErrorContains(t, errors.Unwrap(cause), "private-purge-cause")
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, []string{
				"PUT /api/v1/namespaces/default/secrets/sh.helm.release.v1.example.v1",
				"DELETE /api/v1/namespaces/default/configmaps/ordinary-object",
				"DELETE /api/v1/namespaces/default/secrets/sh.helm.release.v1.example.v1",
			}, releaseMutations(backend.takeRequests()))
			backend.mu.Lock()
			names := []string{}
			for path := range backend.objects {
				names = append(names, path)
			}
			backend.mu.Unlock()
			want := []string{"/api/v1/namespaces/default/configmaps/private-kept-object"}
			if fail {
				want = append(want,
					"/api/v1/namespaces/default/secrets/sh.helm.release.v1.example.v1")
			}
			require.ElementsMatch(t, want, names)
		})
	}
}
