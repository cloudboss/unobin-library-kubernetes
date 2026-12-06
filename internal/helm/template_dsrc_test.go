package helm

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	config "github.com/cloudboss/unobin-library-kubernetes/config/helm"
	kubernetes "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
)

func TestTemplateClientOnly(t *testing.T) {
	helmEnvironment(t)
	d := TemplateDataSource{Chart: "testdata/charts/template", Name: "example"}
	out, err := d.Read(t.Context(), &config.Configuration{
		Namespace: new("team"), Kubernetes: &kubernetes.Configuration{
			Server: new("http://127.0.0.1:1"),
		},
	})
	require.NoError(t, err)
	want := "---\n# Source: template/templates/main.yaml\n" +
		"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: example\n  namespace: team\n" +
		"data:\n  install: \"true\"\n  upgrade: \"false\"\n  message: \"original\"\n"
	require.Equal(t, &TemplateDataSourceOutput{
		Manifest: want, Manifests: map[string]string{"templates/main.yaml": want},
		Crds: []string{}, Notes: "",
	}, out)
}

func TestTemplateDocumentOrderAndRepeatedFilters(t *testing.T) {
	helmEnvironment(t)
	d := TemplateDataSource{Chart: "testdata/charts/template-order", Name: "example"}
	var want strings.Builder
	for i := range 12 {
		fmt.Fprintf(&want, "---\n# Source: order/templates/many.yaml\n"+
			"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: item-%d\n", i)
	}
	out, err := d.Read(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, &TemplateDataSourceOutput{
		Manifest: want.String(), Manifests: map[string]string{"templates/many.yaml": want.String()},
		Crds: []string{},
	}, out)
	repeated, err := d.Read(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, out, repeated)
	d.ShowOnly = new([]*string{new("templates/*"), nil, new(""), new("templates/many.yaml")})
	var duplicate strings.Builder
	for i := range 12 {
		for range 2 {
			fmt.Fprintf(&duplicate, "---\n# Source: order/templates/many.yaml\n"+
				"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: item-%d\n", i)
		}
	}
	out, err = d.Read(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, duplicate.String(), out.Manifest)
	require.Equal(t, map[string]string{"templates/many.yaml": duplicate.String()}, out.Manifests)
	d.ShowOnly = new([]*string{new("templates/*"), new("absent")})
	out, err = d.Read(t.Context(), nil)
	require.ErrorContains(t, err, "did not match")
	require.Nil(t, out)
	d.ShowOnly = new([]*string{new("templates/*"), new("[")})
	out, err = d.Read(t.Context(), nil)
	require.ErrorContains(t, err, "invalid helm show-only pattern")
	require.Nil(t, out)
}

func TestTemplateEmptyAndNoSource(t *testing.T) {
	helmEnvironment(t)
	d := TemplateDataSource{Chart: "testdata/charts/template-empty", Name: "empty"}
	out, err := d.Read(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, &TemplateDataSourceOutput{
		Manifests: map[string]string{}, Crds: []string{},
	}, out)
	d.Chart = "testdata/charts/template"
	d.Postrender = &Postrender{BinaryPath: "testdata/programs/template-no-source"}
	out, err = d.Read(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"": out.Manifest}, out.Manifests)
	require.Equal(t, "---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: empty\n"+
		"  namespace: default\ndata:\n  install: \"true\"\n  upgrade: \"false\"\n"+
		"  message: \"original\"\n", out.Manifest)
	d.ShowOnly = new([]*string{nil, new("")})
	same, err := d.Read(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, out, same)
	d.ShowOnly = new([]*string{new("*")})
	out, err = d.Read(t.Context(), nil)
	require.ErrorContains(t, err, "show-only")
	require.Nil(t, out)
}

func TestTemplateFilterMixedSourceComments(t *testing.T) {
	helmEnvironment(t)
	d := TemplateDataSource{
		Chart: "testdata/charts/template-rich", Name: "example", DisableWebhooks: new(true),
		Postrender: &Postrender{BinaryPath: "testdata/programs/template-mixed-source"},
	}
	named := "---\n# Source: rich/main.yaml\napiVersion: v1\nkind: ConfigMap\n" +
		"metadata:\n  name: original\n"
	anonymous := "---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: child-original\n"
	parentCRD, err := os.ReadFile("testdata/charts/template-rich/crds/widgets.yaml")
	require.NoError(t, err)
	childCRD, err := os.ReadFile("testdata/charts/template-rich/charts/child/crds/children.yaml")
	require.NoError(t, err)
	out, err := d.Read(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, &TemplateDataSourceOutput{
		Manifest: anonymous + named, Manifests: map[string]string{"": anonymous, "main.yaml": named},
		Crds: []string{string(parentCRD), string(childCRD)}, Notes: "parent original\n",
	}, out)
	d.ShowOnly = new([]*string{new("*"), new("main.yaml")})
	out, err = d.Read(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, &TemplateDataSourceOutput{
		Manifest: named + named, Manifests: map[string]string{"main.yaml": named + named},
		Crds: []string{string(parentCRD), string(childCRD)}, Notes: "parent original\n",
	}, out)
	for _, pattern := range []string{"absent", "["} {
		d.ShowOnly = new([]*string{new("*"), &pattern})
		out, err = d.Read(t.Context(), nil)
		require.ErrorContains(t, err, "show-only")
		require.Nil(t, out)
	}
}

func TestTemplateHooksNotesCrdsAndPostrenderer(t *testing.T) {
	helmEnvironment(t)
	d := TemplateDataSource{Chart: "testdata/charts/template-rich", Name: "example"}
	out, err := d.Read(t.Context(), nil)
	require.NoError(t, err)
	regular := "---\n# Source: rich/templates/main.yaml\napiVersion: v1\nkind: ConfigMap\n" +
		"metadata:\n  name: original\n"
	child := "---\n# Source: rich/charts/child/templates/main.yaml\n" +
		"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: child-original\n"
	hook := "---\n# Source: rich/templates/hook.yaml\napiVersion: v1\nkind: ConfigMap\n" +
		"metadata:\n  name: hook-original\n  annotations:\n    helm.sh/hook: pre-install\n"
	testHook := "---\n# Source: rich/templates/test.yaml\napiVersion: v1\nkind: ConfigMap\n" +
		"metadata:\n  name: test-original\n  annotations:\n    helm.sh/hook: post-install,test\n"
	rawParent, err := os.ReadFile("testdata/charts/template-rich/crds/widgets.yaml")
	require.NoError(t, err)
	rawChild, err := os.ReadFile("testdata/charts/template-rich/charts/child/crds/children.yaml")
	require.NoError(t, err)
	require.Equal(t, &TemplateDataSourceOutput{
		Manifest: child + regular + hook + testHook,
		Manifests: map[string]string{
			"templates/main.yaml": regular, "charts/child/templates/main.yaml": child,
			"templates/hook.yaml": hook, "templates/test.yaml": testHook,
		},
		Notes: "parent original\n", Crds: []string{string(rawParent), string(rawChild)},
	}, out)
	d.IncludeCrds = new(true)
	d.RenderSubchartNotes = new(true)
	d.Postrender = &Postrender{
		BinaryPath: "testdata/programs/template-render", Args: new([]string{"changed"}),
	}
	out, err = d.Read(t.Context(), nil)
	require.NoError(t, err)
	parentCRD := "---\n# Source: rich/crds/widgets.yaml\n" +
		strings.TrimSpace(strings.ReplaceAll(string(rawParent), "original", "changed")) + "\n"
	childCRD := "---\n# Source: rich/charts/child/crds/children.yaml\n" +
		strings.TrimSpace(strings.ReplaceAll(string(rawChild), "original", "changed")) + "\n"
	require.Equal(t, parentCRD+childCRD+strings.ReplaceAll(child+regular, "original", "changed")+
		hook+testHook, out.Manifest)
	require.Equal(t, map[string]string{
		"crds/widgets.yaml": parentCRD, "charts/child/crds/children.yaml": childCRD,
		"templates/main.yaml":              strings.ReplaceAll(regular, "original", "changed"),
		"charts/child/templates/main.yaml": strings.ReplaceAll(child, "original", "changed"),
		"templates/hook.yaml":              hook, "templates/test.yaml": testHook,
	}, out.Manifests)
	require.Equal(t, []string{string(rawParent), string(rawChild)}, out.Crds)
	require.Contains(t, []string{"parent original\n\nchild original\n",
		"child original\n\nparent original\n"}, out.Notes)
	d.SkipTests = new(true)
	out, err = d.Read(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, parentCRD+childCRD+strings.ReplaceAll(child+regular, "original", "changed")+
		hook, out.Manifest)
	d.ShowOnly = new([]*string{new("templates/hook.yaml")})
	out, err = d.Read(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, hook, out.Manifest)
	require.Equal(t, map[string]string{"templates/hook.yaml": hook}, out.Manifests)
	require.Equal(t, []string{string(rawParent), string(rawChild)}, out.Crds)
	d.ShowOnly = nil
	d.DisableWebhooks = new(true)
	d.Values = new([]*string{new("child:\n  enabled: false")})
	out, err = d.Read(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, parentCRD+strings.ReplaceAll(regular, "original", "changed"), out.Manifest)
	require.Equal(t, map[string]string{
		"crds/widgets.yaml":   parentCRD,
		"templates/main.yaml": strings.ReplaceAll(regular, "original", "changed"),
	}, out.Manifests)
	require.Equal(t, []string{string(rawParent)}, out.Crds)
	require.Equal(t, "parent original\n", out.Notes)
}

func TestTemplateCapabilitiesAndErrors(t *testing.T) {
	helmEnvironment(t)
	d := TemplateDataSource{
		Chart: "testdata/charts/template-capabilities", Name: "example",
		KubeVersion: new("1.29.7"), APIVersions: new([]string{"example.test/v1/Widget"}),
	}
	out, err := d.Read(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, "---\n# Source: capabilities/templates/main.yaml\n"+
		"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: example\ndata:\n"+
		"  version: \"v1.29.7\"\n  api: \"true\"\n  default: \"true\"\n  lookup: \"true\"\n",
		out.Manifest)
	for _, mutate := range []func(*TemplateDataSource){
		func(d *TemplateDataSource) { d.KubeVersion = new("bad-version") },
		func(d *TemplateDataSource) { d.Values = new([]*string{new("bad: [secret-canary")}) },
		func(d *TemplateDataSource) {
			d.Postrender = &Postrender{BinaryPath: "missing-binary"}
		},
		func(d *TemplateDataSource) {
			d.Postrender = &Postrender{BinaryPath: "testdata/programs/template-fail"}
		},
		func(d *TemplateDataSource) {
			d.SetSensitive = new([]SensitiveSetValue{{Name: "token", Value: "secret-canary",
				Type: new("unknown")}})
		},
	} {
		broken := d
		mutate(&broken)
		out, err := broken.Read(t.Context(), nil)
		require.Error(t, err)
		require.NotContains(t, err.Error(), "secret-canary")
		require.NotContains(t, err.Error(), "secret-renderer-canary")
		require.Nil(t, out)
	}
	literal := TemplateDataSource{
		Chart: "testdata/charts/template", Name: "example",
		SetSensitive: new([]SensitiveSetValue{{
			Name: "message", Value: "literal-secret", Type: new("literal"),
		}}),
	}
	out, err = literal.Read(t.Context(), nil)
	require.NoError(t, err)
	require.Contains(t, out.Manifest, `message: "literal-secret"`)
}

func TestTemplateReadFailuresAndNotesOnly(t *testing.T) {
	helmEnvironment(t)
	d := TemplateDataSource{Chart: "testdata/charts/template-notes", Name: "example"}
	out, err := d.Read(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, &TemplateDataSourceOutput{
		Manifests: map[string]string{}, Crds: []string{}, Notes: "only notes\n",
	}, out)
	for _, chart := range []string{
		"template-failure", "template-schema", "template-incompatible", "missing",
	} {
		t.Run(chart, func(t *testing.T) {
			d.Chart = "testdata/charts/" + chart
			d.Values = new([]*string{new("message: secret-value-canary")})
			out, err := d.Read(t.Context(), nil)
			require.Error(t, err)
			require.Nil(t, out)
			require.NotContains(t, err.Error(), "secret-value-canary")
			require.NotNil(t, errors.Unwrap(err))
		})
	}
}

func TestTemplateAliasNamespacesAndClientOnlyRequests(t *testing.T) {
	helmEnvironment(t)
	var requests []string
	var requestsMu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestsMu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		requestsMu.Unlock()
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	kube := &kubernetes.Configuration{Server: &server.URL}
	first := &config.Configuration{Kubernetes: kube, Namespace: new("first")}
	second := &config.Configuration{Kubernetes: kube, Namespace: new("second")}
	d := TemplateDataSource{Chart: "testdata/charts/template", Name: "example"}
	for _, c := range []*config.Configuration{first, second} {
		out, err := d.Read(t.Context(), c)
		require.NoError(t, err)
		require.Contains(t, out.Manifest, "namespace: "+*c.Namespace+"\n")
	}
	d.Namespace = new("explicit")
	out, err := d.Read(t.Context(), first)
	require.NoError(t, err)
	require.Contains(t, out.Manifest, "namespace: explicit\n")
	require.Equal(t, &config.Configuration{Kubernetes: kube, Namespace: new("first")}, first)
	require.Equal(t, &config.Configuration{Kubernetes: kube, Namespace: new("second")}, second)
	require.Nil(t, kube.Namespace)
	require.Empty(t, requests)
	d.Validate = new(true)
	out, err = d.Read(t.Context(), first)
	require.Error(t, err)
	require.Nil(t, out)
	require.Equal(t, []string{"GET /version"}, requests)
}

func TestTemplateReadOnlyClusterValidation(t *testing.T) {
	helmEnvironment(t)
	for _, mode := range []string{"success", "openapi", "ownership", "discovery"} {
		t.Run(mode, func(t *testing.T) {
			var requests []string
			var requestsMu sync.Mutex
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requestsMu.Lock()
				requests = append(requests, r.Method+" "+r.URL.Path)
				requestsMu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				if r.Method != http.MethodGet {
					t.Errorf("unexpected mutation: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusMethodNotAllowed)
					return
				}
				switch r.URL.Path {
				case "/version":
					_, _ = io.WriteString(w, `{"major":"1","minor":"31","gitVersion":"v1.31.2"}`)
				case "/api":
					_, _ = io.WriteString(w, `{"kind":"APIVersions","versions":["v1"]}`)
				case "/apis":
					if mode == "discovery" {
						w.WriteHeader(http.StatusForbidden)
						return
					}
					_, _ = io.WriteString(w, `{"kind":"APIGroupList","groups":[]}`)
				case "/api/v1":
					_, _ = io.WriteString(w, `{"kind":"APIResourceList","groupVersion":"v1",`+
						`"resources":[{"name":"configmaps","singularName":"configmap",`+
						`"namespaced":true,"kind":"ConfigMap","verbs":["get","list"]}]}`)
				case "/api/v1/namespaces/team/configmaps/example":
					if mode == "ownership" {
						_, _ = io.WriteString(w, `{"apiVersion":"v1","kind":"ConfigMap",`+
							`"metadata":{"name":"example","namespace":"team"}}`)
						return
					}
					w.WriteHeader(http.StatusNotFound)
					_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1",`+
						`"status":"Failure","reason":"NotFound","code":404}`)
				default:
					w.WriteHeader(http.StatusForbidden)
				}
			}))
			defer server.Close()
			d := TemplateDataSource{
				Chart: "testdata/charts/template-capabilities", Name: "example",
				Validate: new(true), DisableOpenapiValidation: new(mode != "openapi"),
				KubeVersion: new("1.29.7"), APIVersions: new([]string{"example.test/v1/Widget"}),
			}
			out, err := d.Read(t.Context(), &config.Configuration{
				Namespace: new("team"), Kubernetes: &kubernetes.Configuration{Server: &server.URL},
			})
			if mode == "success" {
				require.NoError(t, err)
				require.Equal(t, "---\n# Source: capabilities/templates/main.yaml\n"+
					"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: example\ndata:\n"+
					"  version: \"v1.31.2\"\n  api: \"false\"\n  default: \"true\"\n"+
					"  lookup: \"true\"\n", out.Manifest)
				require.Contains(t, requests, "GET /api/v1/namespaces/team/configmaps/example")
			} else {
				require.Error(t, err)
				require.Nil(t, out)
			}
			for _, request := range requests {
				require.True(t, strings.HasPrefix(request, "GET "), request)
				require.NotContains(t, request, "/remote")
				require.NotContains(t, request, "/secrets")
			}
		})
	}
}

func TestTemplateCoalesceDiagnostics(t *testing.T) {
	helmEnvironment(t)
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })
	marker := filepath.Join(t.TempDir(), "postrenderer-called")
	d := TemplateDataSource{
		Chart: "testdata/charts/template-conflict", Name: "example",
		Values: new([]*string{new("outer:\n  inner: scalar")}),
		Postrender: &Postrender{
			BinaryPath: "testdata/programs/template-observe", Args: new([]string{marker}),
		},
	}
	out, err := d.Read(t.Context(), nil)
	assert.Error(t, err)
	assert.Nil(t, out)
	if err != nil {
		assert.NotContains(t, err.Error(), "chart-secret-canary")
	}
	assert.NotContains(t, logs.String(), "chart-secret-canary")
	_, statErr := os.Stat(marker)
	assert.ErrorIs(t, statErr, os.ErrNotExist)
}

func TestTemplateConflictBeforeClusterValidation(t *testing.T) {
	helmEnvironment(t)
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.Path)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	d := TemplateDataSource{
		Chart: "testdata/charts/template-conflict", Name: "example", Validate: new(true),
		Values: new([]*string{new("outer:\n  inner: scalar")}),
	}
	out, err := d.Read(t.Context(), &config.Configuration{
		Kubernetes: &kubernetes.Configuration{Server: &server.URL},
	})
	require.Error(t, err)
	require.Nil(t, out)
	require.Empty(t, requests)
}

func TestTemplateVerificationKeyringDefaults(t *testing.T) {
	helmEnvironment(t)
	taskHome := t.TempDir()
	t.Setenv("HOME", taskHome)
	_, archive, _ := chartArchive(t, "1.0.0")
	require.NoError(t, os.WriteFile(archive+".prov", []byte("invalid signature"), 0o600))
	for _, input := range []struct {
		keyring *string
		path    string
	}{
		{nil, filepath.Join(taskHome, ".gnupg", "pubring.gpg")},
		{new(""), ""},
		{new("explicit-keyring"), "explicit-keyring"},
	} {
		d := TemplateDataSource{
			Chart: archive, Name: "example", Verify: new(true), Keyring: input.keyring,
		}
		out, err := d.Read(t.Context(), nil)
		require.Error(t, err)
		require.Nil(t, out)
		var pathError *os.PathError
		require.ErrorAs(t, err, &pathError)
		require.Equal(t, input.path, pathError.Path)
		require.ErrorContains(t, err, "acquire Helm chart:")
	}
}

func TestTemplateCompatibleCoalescingAndRawReplacement(t *testing.T) {
	helmEnvironment(t)
	for _, input := range []struct {
		values []*string
		value  string
	}{
		{
			values: []*string{
				new("outer:\n  inner:\n    credential: first"),
				new("outer:\n  inner: discarded-scalar"),
				new("outer:\n  inner:\n    credential: final"),
			},
			value: `"map[credential:final]"`,
		},
		{values: []*string{new("outer:\n  inner: null")}, value: ""},
	} {
		d := TemplateDataSource{
			Chart: "testdata/charts/template-conflict", Name: "example", Values: &input.values,
		}
		out, err := d.Read(t.Context(), nil)
		require.NoError(t, err)
		want := "---\n# Source: conflict/templates/main.yaml\napiVersion: v1\nkind: ConfigMap\n" +
			"metadata:\n  name: example\ndata:\n  value:"
		if input.value != "" {
			want += " " + input.value
		}
		want += "\n"
		require.Equal(t, &TemplateDataSourceOutput{
			Manifest: want, Manifests: map[string]string{"templates/main.yaml": want}, Crds: []string{},
		}, out)
	}
}

func TestTemplateSourceRegexAnchoredAtLineStart(t *testing.T) {
	require.Equal(t, "templates/main.yaml", templateDocumentName(
		"# Source: app/templates/main.yaml\napiVersion: v1\n",
	))
	require.Equal(t, "", templateDocumentName(
		"apiVersion: v1\ndata:\n  note: \"# Source: fake/evil.yaml\"\n",
	))
	require.Equal(t, "", templateDocumentName(
		"apiVersion: v1\ndata:\n  # Source: fake/evil.yaml\n",
	))
}
