package v1_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"testing"
	"time"

	"github.com/cloudboss/unobin/pkg/runtime"
	"github.com/stretchr/testify/require"
	jsonpatch "gopkg.in/evanphx/json-patch.v4"
	schedulingv1 "k8s.io/api/scheduling/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/cloudboss/unobin-library-kubernetes/config"
	scheduling "github.com/cloudboss/unobin-library-kubernetes/internal/api/scheduling/v1"
)

const classPath = "/apis/scheduling.k8s.io/v1/priorityclasses"

type request struct {
	method string
	path   string
	token  string
	body   string
}

func classAPI(
	t *testing.T, handler func(http.ResponseWriter, request),
) (*config.Configuration, *[]request) {
	t.Helper()
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "missing"))
	var requests []request
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		call := request{req.Method, req.URL.Path, req.Header.Get("Authorization"), string(body)}
		requests = append(requests, call)
		if req.Method == http.MethodPatch {
			if req.Header.Get("Content-Type") != string(types.JSONPatchType) {
				t.Errorf("unexpected patch type %q", req.Header.Get("Content-Type"))
			}
		}
		w.Header().Set("Content-Type", "application/json")
		handler(w, call)
	}))
	t.Cleanup(server.Close)
	return &config.Configuration{Server: &server.URL, InsecureSkipTLSVerify: new(true)}, &requests
}

func response(t *testing.T, w http.ResponseWriter, value any) {
	t.Helper()
	if err := json.NewEncoder(w).Encode(value); err != nil {
		t.Error(err)
	}
}

func TestPriorityClassCreateRequests(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*scheduling.PriorityClassResource)
		body string
	}{
		{"omitted defaults", func(r *scheduling.PriorityClassResource) {},
			`{"metadata":{"name":"example","creationTimestamp":null},` +
				`"value":0,"preemptionPolicy":"PreemptLowerPriority"}`},
		{"explicit defaults", func(r *scheduling.PriorityClassResource) {
			r.Description, r.GlobalDefault, r.PreemptionPolicy =
				new(""), new(false), new("PreemptLowerPriority")
			r.Metadata.Annotations, r.Metadata.Labels =
				new(map[string]string{}), new(map[string]string{})
		}, `{"metadata":{"name":"example","creationTimestamp":null},` +
			`"value":0,"preemptionPolicy":"PreemptLowerPriority"}`},
		{"generated negative", func(r *scheduling.PriorityClassResource) {
			r.Metadata.Name, r.Metadata.GenerateName = nil, new("example-")
			r.Metadata.Annotations = new(map[string]string{"example.com/desc": "annotation"})
			r.Metadata.Labels = new(map[string]string{"example.com/team": "label"})
			r.Value, r.Description, r.GlobalDefault, r.PreemptionPolicy =
				-19, new("example priority"), new(true), new("Never")
		}, `{"metadata":{"generateName":"example-","creationTimestamp":null,` +
			`"annotations":{"example.com/desc":"annotation"},"labels":{"example.com/team":"label"}},` +
			`"value":-19,"description":"example priority","globalDefault":true,` +
			`"preemptionPolicy":"Never"}`},
		{"narrowed", func(r *scheduling.PriorityClassResource) {
			r.Value = 2147483648
		}, `{"metadata":{"name":"example","creationTimestamp":null},` +
			`"value":-2147483648,"preemptionPolicy":"PreemptLowerPriority"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const actualName = "example-actual"
			c, calls := classAPI(t, func(w http.ResponseWriter, req request) {
				obj := &schedulingv1.PriorityClass{
					ObjectMeta: metav1.ObjectMeta{Name: actualName, UID: "uid", ResourceVersion: "5"},
					Value:      -42, Description: "refreshed", GlobalDefault: true,
				}
				switch req.method {
				case http.MethodPost:
					response(t, w, &schedulingv1.PriorityClass{
						ObjectMeta: metav1.ObjectMeta{Name: actualName, UID: "uid"},
						Value:      91,
					})
				case http.MethodGet:
					response(t, w, obj)
				default:
					t.Error(fmt.Errorf("unexpected method %s", req.method))
					w.WriteHeader(http.StatusMethodNotAllowed)
				}
			})
			r := &scheduling.PriorityClassResource{
				Metadata: scheduling.PriorityClassMetadata{Name: new("example")},
			}
			tc.edit(r)
			got, err := r.Create(t.Context(), c)
			require.NoError(t, err)
			post := (*calls)[0]
			require.Equal(t, []request{
				{method: "POST", path: classPath, body: post.body},
				{method: "GET", path: classPath + "/" + actualName},
			}, *calls)
			want := `{"kind":"PriorityClass","apiVersion":"scheduling.k8s.io/v1",` + tc.body[1:]
			require.JSONEq(t, want, post.body)
			require.Equal(t, &scheduling.PriorityClassResourceOutput{
				Server: *c.Server, APIVersion: "scheduling.k8s.io/v1", Kind: "PriorityClass",
				Metadata: scheduling.PriorityClassMetadataOutput{
					Name: actualName, UID: "uid",
					Annotations: map[string]string{}, Labels: map[string]string{},
				},
				Value: -42, Description: "refreshed", GlobalDefault: true,
			}, got)
		})
	}
}

type prior = runtime.Prior[
	scheduling.PriorityClassResource, *scheduling.PriorityClassResourceOutput, *config.Configuration,
]

func savedClass(c *config.Configuration, name, uid string) *scheduling.PriorityClassResourceOutput {
	return &scheduling.PriorityClassResourceOutput{
		Server: *c.Server, APIVersion: "scheduling.k8s.io/v1", Kind: "PriorityClass",
		Metadata:         scheduling.PriorityClassMetadataOutput{Name: name, UID: uid},
		PreemptionPolicy: "PreemptLowerPriority",
	}
}

func failure(t *testing.T, w http.ResponseWriter, code int, reason metav1.StatusReason) {
	t.Helper()
	w.WriteHeader(code)
	response(t, w, metav1.Status{
		Status: "Failure", Reason: reason, Code: int32(code), Message: string(reason),
	})
}

func patchClass(body string, obj *schedulingv1.PriorityClass) (*schedulingv1.PriorityClass, error) {
	patch, err := jsonpatch.DecodePatch([]byte(body))
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(struct {
		*schedulingv1.PriorityClass
		Description   string `json:"description"`
		GlobalDefault bool   `json:"globalDefault"`
	}{obj, obj.Description, obj.GlobalDefault})
	if err != nil {
		return nil, err
	}
	changed, err := patch.Apply(encoded)
	if err != nil {
		return nil, err
	}
	out := &schedulingv1.PriorityClass{}
	return out, json.Unmarshal(changed, out)
}

func stateAPI(
	t *testing.T, afterCreate func(*schedulingv1.PriorityClass),
) (*config.Configuration, *[]request, map[string]*schedulingv1.PriorityClass) {
	t.Helper()
	objects := map[string]*schedulingv1.PriorityClass{}
	nextUID := 0
	c, calls := classAPI(t, func(w http.ResponseWriter, req request) {
		name := path.Base(req.path)
		obj := objects[name]
		switch req.method {
		case http.MethodPost:
			created := &schedulingv1.PriorityClass{}
			if err := json.Unmarshal([]byte(req.body), created); err != nil {
				t.Error(err)
				failure(t, w, 400, metav1.StatusReasonBadRequest)
				return
			}
			if created.Name == "" {
				created.Name = created.GenerateName + "actual"
			}
			if objects[created.Name] != nil {
				failure(t, w, 409, metav1.StatusReasonAlreadyExists)
				return
			}
			nextUID++
			created.UID = types.UID(fmt.Sprintf("uid-%d", nextUID))
			objects[created.Name] = created
			response(t, w, created)
			if afterCreate != nil {
				afterCreate(created)
			}
		case http.MethodGet:
			if obj == nil {
				failure(t, w, 404, metav1.StatusReasonNotFound)
				return
			}
			response(t, w, obj)
		case http.MethodPatch:
			if obj == nil {
				failure(t, w, 404, metav1.StatusReasonNotFound)
				return
			}
			updated, err := patchClass(req.body, obj)
			if err != nil {
				failure(t, w, 422, metav1.StatusReasonInvalid)
				return
			}
			objects[name] = updated
			response(t, w, &schedulingv1.PriorityClass{
				ObjectMeta: metav1.ObjectMeta{Name: name, UID: obj.UID},
				Value:      91, Description: "patch response",
			})
		case http.MethodDelete:
			if obj == nil {
				failure(t, w, 404, metav1.StatusReasonNotFound)
				return
			}
			var options metav1.DeleteOptions
			if err := json.Unmarshal([]byte(req.body), &options); err != nil {
				t.Error(err)
				failure(t, w, 400, metav1.StatusReasonBadRequest)
				return
			}
			if options.Preconditions == nil || options.Preconditions.UID == nil ||
				*options.Preconditions.UID != obj.UID {
				failure(t, w, 409, metav1.StatusReasonConflict)
				return
			}
			delete(objects, name)
			response(t, w, metav1.Status{Status: "Success"})
		default:
			t.Errorf("unexpected request %s %s", req.method, req.path)
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	return c, calls, objects
}

func getClass(name string) request {
	return request{method: "GET", path: classPath + "/" + name}
}

func deleteClass(name, uid string) request {
	body := fmt.Sprintf(`{"kind":"DeleteOptions","apiVersion":"scheduling.k8s.io/v1",`+
		`"preconditions":{"uid":%q}}`+"\n", uid)
	return request{method: "DELETE", path: classPath + "/" + name, body: body}
}

func TestPriorityClassMetadataProjection(t *testing.T) {
	c, calls, objects := stateAPI(t, nil)
	raw := map[string]string{
		"tracking.kubernetes.io/explicit":                        "tracked",
		"ignored.example.org/explicit":                           "tracked regex",
		"controller.kubernetes.io/hidden":                        "internal",
		"deprecated.daemonset.template.generation":               "marker",
		"app.kubernetes.io/name":                                 "exempt",
		"service.beta.kubernetes.io/load-balancer-source-ranges": "exempt",
		"ignored.example.org/managed":                            "matched regex",
		"ordinary":                                               "ordinary",
	}
	objects["example"] = &schedulingv1.PriorityClass{
		ObjectMeta: metav1.ObjectMeta{
			Name: "example", UID: "uid", GenerateName: "example-",
			Annotations: raw, Labels: raw, ResourceVersion: "345", Generation: 36,
		},
		Value: -3, Description: "observed", GlobalDefault: true,
	}
	tracked := map[string]string{
		"tracking.kubernetes.io/explicit": "desired", "ignored.example.org/explicit": "desired",
	}
	r := &scheduling.PriorityClassResource{
		IgnoreAnnotations: new([]string{`^ignored[.]example[.]org/`}),
		IgnoreLabels:      new([]string{`^ignored[.]example[.]org/`}),
		Metadata:          scheduling.PriorityClassMetadata{Annotations: &tracked, Labels: &tracked},
	}
	saved := savedClass(c, "example", "uid")
	projected, err := r.Read(t.Context(), c, prior{Inputs: *r, Outputs: saved})
	require.NoError(t, err)
	want := map[string]string{
		"tracking.kubernetes.io/explicit":                        "tracked",
		"ignored.example.org/explicit":                           "tracked regex",
		"app.kubernetes.io/name":                                 "exempt",
		"service.beta.kubernetes.io/load-balancer-source-ranges": "exempt",
		"ordinary": "ordinary",
	}
	require.Equal(t, &scheduling.PriorityClassResourceOutput{
		Server: *c.Server, APIVersion: "scheduling.k8s.io/v1", Kind: "PriorityClass",
		Metadata: scheduling.PriorityClassMetadataOutput{
			Name: "example", UID: "uid", GenerateName: "example-", Labels: want, Annotations: want,
		},
		Value: -3, Description: "observed", GlobalDefault: true, PreemptionPolicy: "",
	}, projected)
	require.Equal(t, []request{getClass("example")}, *calls)
}

func TestPriorityClassUpdatePatch(t *testing.T) {
	c, calls, objects := stateAPI(t, nil)
	r := &scheduling.PriorityClassResource{
		Metadata: scheduling.PriorityClassMetadata{GenerateName: new("example-")},
	}
	baseline, err := r.Create(t.Context(), c)
	require.NoError(t, err)
	name := "example-actual"
	require.Equal(t, name, baseline.Metadata.Name)
	require.Equal(t, "example-", baseline.Metadata.GenerateName)
	require.Equal(t, []request{
		{method: "POST", path: classPath, body: (*calls)[0].body}, getClass(name),
	}, *calls)

	live := objects[name]
	live.Annotations = map[string]string{
		"example.com/stale": "gone", "example.com/change": "old",
		"kubernetes.io/controller": "kept",
	}
	live.Labels = map[string]string{"example.com/owner": "old", "kubernetes.io/controller": "kept"}
	observation, err := r.Read(t.Context(), c, prior{Inputs: *r, Outputs: baseline})
	require.NoError(t, err)
	r.Metadata.Annotations = new(map[string]string{
		"example.com/add": "", "example.com/change": "new",
	})
	r.Metadata.Labels = new(map[string]string{"example.com/owner": "new"})
	r.Description, r.GlobalDefault = new("configured"), new(true)
	before := len(*calls)
	updated, err := r.Update(t.Context(), c, prior{Outputs: baseline, Observed: observation})
	require.NoError(t, err)
	require.Equal(t, []request{
		{method: "PATCH", path: classPath + "/" + name,
			body: `[{"op":"test","path":"/metadata/uid","value":"uid-1"},` +
				`{"op":"add","path":"/metadata/annotations/example.com~1add","value":""},` +
				`{"op":"replace","path":"/metadata/annotations/example.com~1change","value":"new"},` +
				`{"op":"remove","path":"/metadata/annotations/example.com~1stale"},` +
				`{"op":"replace","path":"/metadata/labels/example.com~1owner","value":"new"},` +
				`{"op":"replace","path":"/description","value":"configured"},` +
				`{"op":"replace","path":"/globalDefault","value":true}]`},
		getClass(name),
	}, (*calls)[before:])
	require.Equal(t, &scheduling.PriorityClassResourceOutput{
		Server: *c.Server, APIVersion: "scheduling.k8s.io/v1", Kind: "PriorityClass",
		Metadata: scheduling.PriorityClassMetadataOutput{
			Name: name, GenerateName: "example-", UID: "uid-1",
			Annotations: *r.Metadata.Annotations, Labels: *r.Metadata.Labels,
		},
		Description: "configured", GlobalDefault: true, PreemptionPolicy: "PreemptLowerPriority",
	}, updated)
	require.Equal(t, map[string]string{
		"example.com/add": "", "example.com/change": "new", "kubernetes.io/controller": "kept",
	}, objects[name].Annotations)
	require.Equal(t, map[string]string{
		"example.com/owner": "new", "kubernetes.io/controller": "kept",
	}, objects[name].Labels)

	p := prior{Inputs: *r, Outputs: updated, Observed: updated}
	r.Metadata.Annotations, r.Metadata.Labels = new(map[string]string{}), nil
	r.Description, r.GlobalDefault = nil, nil
	before = len(*calls)
	cleared, err := r.Update(t.Context(), c, p)
	require.NoError(t, err)
	require.Equal(t, []request{
		{method: "PATCH", path: classPath + "/" + name,
			body: `[{"op":"test","path":"/metadata/uid","value":"uid-1"},` +
				`{"op":"remove","path":"/metadata/annotations/example.com~1add"},` +
				`{"op":"remove","path":"/metadata/annotations/example.com~1change"},` +
				`{"op":"remove","path":"/metadata/labels/example.com~1owner"},` +
				`{"op":"replace","path":"/description","value":""},` +
				`{"op":"replace","path":"/globalDefault","value":false}]`},
		getClass(name),
	}, (*calls)[before:])
	require.Equal(t, "", cleared.Description)
	require.False(t, cleared.GlobalDefault)
	require.Equal(t, map[string]string{}, cleared.Metadata.Labels)
	require.Equal(t, map[string]string{}, cleared.Metadata.Annotations)
	require.Equal(t, map[string]string{"kubernetes.io/controller": "kept"}, objects[name].Annotations)
	require.Equal(t, map[string]string{"kubernetes.io/controller": "kept"}, objects[name].Labels)

	p = prior{Inputs: *r, Outputs: cleared, Observed: cleared}
	r.Metadata.Annotations = new(map[string]string{"example.com/add": ""})
	r.Metadata.Labels = new(map[string]string{"example.com/owner": "new"})
	before = len(*calls)
	added, err := r.Update(t.Context(), c, p)
	require.NoError(t, err)
	require.Equal(t, []request{
		{method: "PATCH", path: classPath + "/" + name,
			body: `[{"op":"test","path":"/metadata/uid","value":"uid-1"},` +
				`{"op":"add","path":"/metadata/annotations","value":{"example.com/add":""}},` +
				`{"op":"add","path":"/metadata/labels","value":{"example.com/owner":"new"}}]`},
		getClass(name),
	}, (*calls)[before:])
	require.Equal(t, map[string]string{"example.com/add": ""}, objects[name].Annotations)
	require.Equal(t, map[string]string{"example.com/owner": "new"}, objects[name].Labels)

	before = len(*calls)
	for range 2 {
		require.NoError(t, r.Delete(t.Context(), c, prior{Outputs: added}))
	}
	require.Equal(t, []request{
		deleteClass(name, "uid-1"), deleteClass(name, "uid-1"),
	}, (*calls)[before:])
}

func TestPriorityClassAdoptsPreviouslyHiddenKey(t *testing.T) {
	c, calls, objects := stateAPI(t, nil)
	objects["example"] = &schedulingv1.PriorityClass{
		ObjectMeta: metav1.ObjectMeta{
			Name: "example", UID: "uid",
			Annotations: map[string]string{"kubernetes.io/adopt": "old", "kubernetes.io/keep": "keep"},
		},
	}
	saved := savedClass(c, "example", "uid")
	r := &scheduling.PriorityClassResource{
		Metadata: scheduling.PriorityClassMetadata{Name: new("example")},
	}
	old, err := r.Read(t.Context(), c, prior{Outputs: saved})
	require.NoError(t, err)
	require.Equal(t, map[string]string{}, old.Metadata.Annotations)
	r.Metadata.Annotations = new(map[string]string{"kubernetes.io/adopt": "new"})
	updated, err := r.Update(t.Context(), c, prior{Outputs: saved, Observed: old})
	require.NoError(t, err)
	require.Equal(t, []request{
		getClass("example"), getClass("example"),
		{method: "PATCH", path: classPath + "/example",
			body: `[{"op":"test","path":"/metadata/uid","value":"uid"},` +
				`{"op":"replace","path":"/metadata/annotations/kubernetes.io~1adopt","value":"new"}]`},
		getClass("example"),
	}, *calls)
	require.Equal(t, map[string]string{"kubernetes.io/adopt": "new"}, updated.Metadata.Annotations)
	require.Equal(t, map[string]string{
		"kubernetes.io/adopt": "new", "kubernetes.io/keep": "keep",
	}, objects["example"].Annotations)
}

func TestPriorityClassSavedIdentityGuards(t *testing.T) {
	oldConfig, oldCalls, objects := stateAPI(t, nil)
	current, currentCalls, _ := stateAPI(t, nil)
	current.Token = new("current")
	objects["example"] = &schedulingv1.PriorityClass{
		ObjectMeta: metav1.ObjectMeta{Name: "example", UID: "previous"},
	}
	r := &scheduling.PriorityClassResource{
		Metadata: scheduling.PriorityClassMetadata{Name: new("example")}, Description: new("changed"),
	}
	saved := savedClass(oldConfig, "example", "previous")
	p := prior{Outputs: saved}
	observed, err := r.Read(t.Context(), current, p)
	require.NoError(t, err)
	p.Observed = observed
	objects["example"].UID = "foreign"
	_, err = r.Read(t.Context(), current, p)
	require.ErrorContains(t, err, "UID changed from previous to foreign")
	_, err = r.Update(t.Context(), current, p)
	require.True(t, apierrors.IsInvalid(err), "%v", err)
	err = r.Delete(t.Context(), current, p)
	require.True(t, apierrors.IsConflict(err), "%v", err)
	get := getClass("example")
	get.token = "Bearer current"
	del := deleteClass("example", "previous")
	del.token = "Bearer current"
	require.Equal(t, []request{
		get, get,
		{method: "PATCH", path: classPath + "/example", token: "Bearer current",
			body: `[{"op":"test","path":"/metadata/uid","value":"previous"},` +
				`{"op":"replace","path":"/description","value":"changed"}]`},
		del,
	}, *oldCalls)
	require.Empty(t, *currentCalls)
	require.Equal(t, types.UID("foreign"), objects["example"].UID)
	require.Empty(t, objects["example"].Description)
}

func TestPriorityClassOperationErrors(t *testing.T) {
	r := &scheduling.PriorityClassResource{
		Metadata: scheduling.PriorityClassMetadata{Name: new("example")}, Description: new("changed"),
	}
	for _, tc := range []struct {
		name   string
		method string
		code   int
		reason metav1.StatusReason
		check  func(error) bool
	}{
		{"existing", "POST", 409, metav1.StatusReasonAlreadyExists, apierrors.IsAlreadyExists},
		{"admission", "POST", 422, metav1.StatusReasonInvalid, apierrors.IsInvalid},
		{"forbidden", "GET", 403, metav1.StatusReasonForbidden, apierrors.IsForbidden},
		{"patch conflict", "PATCH", 409, metav1.StatusReasonConflict, apierrors.IsConflict},
		{"delete forbidden", "DELETE", 403, metav1.StatusReasonForbidden, apierrors.IsForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, calls := classAPI(t, func(w http.ResponseWriter, req request) {
				failure(t, w, tc.code, tc.reason)
			})
			saved := savedClass(c, "example", "uid")
			p := prior{Outputs: saved, Observed: saved}
			var err error
			switch tc.method {
			case "POST":
				r.Value = 1000000001
				_, err = r.Create(t.Context(), c)
			case "GET":
				_, err = r.Read(t.Context(), c, p)
			case "PATCH":
				_, err = r.Update(t.Context(), c, p)
			case "DELETE":
				err = r.Delete(t.Context(), c, p)
			}
			require.True(t, tc.check(err), "%v", err)
			want := getClass("example")
			want.method = tc.method
			switch tc.method {
			case "POST":
				want.path, want.body = classPath, (*calls)[0].body
			case "PATCH":
				want.body = `[{"op":"test","path":"/metadata/uid","value":"uid"},` +
					`{"op":"replace","path":"/description","value":"changed"}]`
			case "DELETE":
				want = deleteClass("example", "uid")
			}
			require.Equal(t, []request{want}, *calls)
		})
	}
}

func TestPriorityClassRefreshMissingAndCancellation(t *testing.T) {
	c, calls := classAPI(t, func(w http.ResponseWriter, req request) {
		switch req.method {
		case "GET":
			failure(t, w, 404, metav1.StatusReasonNotFound)
		case "POST", "PATCH":
			response(t, w, &schedulingv1.PriorityClass{
				ObjectMeta: metav1.ObjectMeta{Name: "example", UID: "uid"},
			})
		default:
			t.Errorf("unexpected method %s", req.method)
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	r := &scheduling.PriorityClassResource{
		Metadata: scheduling.PriorityClassMetadata{Name: new("example")}, Description: new("changed"),
	}
	saved := savedClass(c, "example", "uid")
	p := prior{Outputs: saved, Observed: saved}
	_, err := r.Read(t.Context(), c, p)
	require.ErrorIs(t, err, runtime.ErrNotFound)
	_, err = r.Create(t.Context(), c)
	require.True(t, apierrors.IsNotFound(err), "%v", err)
	require.NotErrorIs(t, err, runtime.ErrNotFound)
	_, err = r.Update(t.Context(), c, p)
	require.True(t, apierrors.IsNotFound(err), "%v", err)
	require.NotErrorIs(t, err, runtime.ErrNotFound)
	get := getClass("example")
	require.Equal(t, []request{
		get, {method: "POST", path: classPath, body: (*calls)[1].body}, get,
		{method: "PATCH", path: classPath + "/example",
			body: `[{"op":"test","path":"/metadata/uid","value":"uid"},` +
				`{"op":"replace","path":"/description","value":"changed"}]`},
		get,
	}, *calls)
	before := len(*calls)
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	err = r.Delete(ctx, c, p)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Empty(t, (*calls)[before:])
}
