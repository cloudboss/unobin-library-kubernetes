package v1_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/cloudboss/unobin/pkg/runtime"
	"github.com/stretchr/testify/require"
	jsonpatch "gopkg.in/evanphx/json-patch.v4"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/cloudboss/unobin-library-kubernetes/config"
	svc "github.com/cloudboss/unobin-library-kubernetes/internal/api/storage/v1"
)

const classPath = "/apis/storage.k8s.io/v1/storageclasses"

type request struct {
	method string
	path   string
	token  string
	body   string
}

func storageAPI(t *testing.T, handler http.HandlerFunc) (*config.Configuration, *[]request) {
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
		err = req.Body.Close()
		if err != nil {
			t.Error(err)
		}
		requests = append(requests, request{
			req.Method, req.URL.Path, req.Header.Get("Authorization"), string(body),
		})
		req.Body = io.NopCloser(bytes.NewReader(body))
		w.Header().Set("Content-Type", "application/json")
		handler(w, req)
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

func TestStorageClassCreateRequests(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*svc.StorageClassResource)
		body string
	}{
		{"defaults", func(*svc.StorageClassResource) {}, `{
			"kind":"StorageClass","apiVersion":"storage.k8s.io/v1",
			"metadata":{"generateName":"example-","creationTimestamp":null},
			"provisioner":"example/provisioner","reclaimPolicy":"Delete",
			"volumeBindingMode":"Immediate","allowVolumeExpansion":true
		}`},
		{"explicit", func(r *svc.StorageClassResource) {
			r.ReclaimPolicy = new("Retain")
			r.VolumeBindingMode = new("WaitForFirstConsumer")
			r.AllowVolumeExpansion = new(false)
			r.Metadata.Annotations = &map[string]string{}
			r.Metadata.Labels = &map[string]string{"app": ""}
			r.Parameters = &map[string]string{"option": ""}
			r.MountOptions = &[]string{"z", "a", "z"}
			r.AllowedTopologies = &[]svc.StorageClassTopologyTerm{{
				MatchLabelExpressions: &[]svc.StorageClassTopologyExpression{
					{Key: new("region"), Values: &[]string{"west", "east", "west"}},
					{Key: new("zone"), Values: &[]string{"2", "1"}},
				},
			}}
		}, `{
			"kind":"StorageClass","apiVersion":"storage.k8s.io/v1",
			"metadata":{"generateName":"example-","creationTimestamp":null,"labels":{"app":""}},
			"provisioner":"example/provisioner","parameters":{"option":""},
			"reclaimPolicy":"Retain","volumeBindingMode":"WaitForFirstConsumer",
			"allowVolumeExpansion":false,"mountOptions":["a","z"],
			"allowedTopologies":[{"matchLabelExpressions":[
				{"key":"region","values":["east","west"]},{"key":"zone","values":["1","2"]}
			]}]
		}`},
		{"empty collections", func(r *svc.StorageClassResource) {
			r.Metadata.Annotations = &map[string]string{}
			r.Metadata.Labels = &map[string]string{}
			r.Parameters = &map[string]string{}
			r.MountOptions = &[]string{}
			r.AllowedTopologies = &[]svc.StorageClassTopologyTerm{}
		}, `{
			"kind":"StorageClass","apiVersion":"storage.k8s.io/v1",
			"metadata":{"generateName":"example-","creationTimestamp":null},
			"provisioner":"example/provisioner","reclaimPolicy":"Delete",
			"volumeBindingMode":"Immediate","allowVolumeExpansion":true
		}`},
		{"empty term", func(r *svc.StorageClassResource) {
			r.AllowedTopologies = &[]svc.StorageClassTopologyTerm{{}}
		}, `{
			"kind":"StorageClass","apiVersion":"storage.k8s.io/v1",
			"metadata":{"generateName":"example-","creationTimestamp":null},
			"provisioner":"example/provisioner","reclaimPolicy":"Delete",
			"volumeBindingMode":"Immediate","allowVolumeExpansion":true,
			"allowedTopologies":[{}]
		}`},
		{"empty expression list", func(r *svc.StorageClassResource) {
			r.AllowedTopologies = &[]svc.StorageClassTopologyTerm{{
				MatchLabelExpressions: &[]svc.StorageClassTopologyExpression{},
			}}
		}, `{
			"kind":"StorageClass","apiVersion":"storage.k8s.io/v1",
			"metadata":{"generateName":"example-","creationTimestamp":null},
			"provisioner":"example/provisioner","reclaimPolicy":"Delete",
			"volumeBindingMode":"Immediate","allowVolumeExpansion":true,
			"allowedTopologies":[{}]
		}`},
		{"empty expression", func(r *svc.StorageClassResource) {
			r.AllowedTopologies = &[]svc.StorageClassTopologyTerm{{
				MatchLabelExpressions: &[]svc.StorageClassTopologyExpression{{}},
			}}
		}, `{
			"kind":"StorageClass","apiVersion":"storage.k8s.io/v1",
			"metadata":{"generateName":"example-","creationTimestamp":null},
			"provisioner":"example/provisioner","reclaimPolicy":"Delete",
			"volumeBindingMode":"Immediate","allowVolumeExpansion":true,
			"allowedTopologies":[{"matchLabelExpressions":[{"key":"","values":[]}]}]
		}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stored storagev1.StorageClass
			c, calls := storageAPI(t, func(w http.ResponseWriter, req *http.Request) {
				if req.Method == http.MethodPost {
					if err := json.NewDecoder(req.Body).Decode(&stored); err != nil {
						t.Error(err)
					}
					stored.Name, stored.UID = "example-actual", "uid-1"
					response(t, w, stored)
					return
				}
				stored.Provisioner = "normalized.example/provisioner"
				stored.MountOptions = []string{"remote-z", "remote-a", "remote-z"}
				stored.Labels = map[string]string{"app": "server"}
				response(t, w, stored)
			})
			r := &svc.StorageClassResource{
				Metadata:    svc.StorageClassMetadata{GenerateName: new("example-")},
				Provisioner: "example/provisioner",
			}
			tc.edit(r)
			out, err := r.Create(t.Context(), c)
			require.NoError(t, err)
			require.Equal(t, []request{
				{method: "POST", path: classPath, body: (*calls)[0].body},
				{method: "GET", path: classPath + "/example-actual"},
			}, *calls)
			require.JSONEq(t, tc.body, (*calls)[0].body)
			require.Equal(t, svc.StorageClassMetadataOutput{
				Name: "example-actual", GenerateName: "example-", UID: "uid-1",
				Labels: map[string]string{"app": "server"}, Annotations: map[string]string{},
			}, out.Metadata)
			require.Equal(t, "normalized.example/provisioner", out.Provisioner)
			require.Equal(t, []string{"remote-a", "remote-z"}, out.MountOptions)
			if tc.name == "explicit" {
				require.Equal(t, []svc.StorageClassTopologyTermOutput{{
					MatchLabelExpressions: []svc.StorageClassTopologyExpressionOutput{
						{Key: "region", Values: []string{"east", "west"}},
						{Key: "zone", Values: []string{"1", "2"}},
					},
				}}, out.AllowedTopologies)
			}
		})
	}
}

type prior = runtime.Prior[
	svc.StorageClassResource, *svc.StorageClassResourceOutput, *config.Configuration,
]

func savedClass(c *config.Configuration) prior {
	r := svc.StorageClassResource{
		Metadata: svc.StorageClassMetadata{Name: new("example")}, Provisioner: "example/provisioner",
	}
	return prior{
		Inputs: r,
		Outputs: &svc.StorageClassResourceOutput{
			Server: *c.Server, APIVersion: "storage.k8s.io/v1", Kind: "StorageClass",
			Metadata:    svc.StorageClassMetadataOutput{Name: "example", UID: "uid-1"},
			Provisioner: r.Provisioner, ReclaimPolicy: "Delete",
			VolumeBindingMode: "Immediate", AllowVolumeExpansion: true,
		},
	}
}

func liveClass() *storagev1.StorageClass {
	return &storagev1.StorageClass{
		ObjectMeta:  metav1.ObjectMeta{Name: "example", UID: "uid-1"},
		Provisioner: "example/provisioner", AllowVolumeExpansion: new(true),
		VolumeBindingMode: new(storagev1.VolumeBindingImmediate),
		ReclaimPolicy:     new(corev1.PersistentVolumeReclaimDelete),
	}
}

func failure(t *testing.T, w http.ResponseWriter, code int, reason metav1.StatusReason) {
	t.Helper()
	w.WriteHeader(code)
	response(t, w, metav1.Status{Status: "Failure", Code: int32(code), Reason: reason})
}

func TestStorageClassReadProjection(t *testing.T) {
	obj := liveClass()
	obj.Labels = map[string]string{
		"internal.kubernetes.io/hidden":            "hidden",
		"internal.kubernetes.io/tracked":           "live",
		"example.org/filtered-tracked":             "live",
		"example.org/filtered-other":               "hidden",
		"app.kubernetes.io/name":                   "visible",
		"service.beta.kubernetes.io/example":       "visible",
		"example.org/remote":                       "visible",
		"deprecated.daemonset.template.generation": "hidden",
	}
	obj.Annotations = map[string]string{
		"app.kubernetes.io/name":             "hidden",
		"service.beta.kubernetes.io/example": "visible",
		"internal.kubernetes.io/tracked":     "live",
		"example.org/remote":                 "visible",
	}
	obj.Parameters = map[string]string{"present": "", "new": "live"}
	obj.Provisioner = "edited.example/provisioner"
	obj.MountOptions = []string{"z", "a", "z"}
	obj.ReclaimPolicy = new(corev1.PersistentVolumeReclaimRetain)
	obj.VolumeBindingMode = new(storagev1.VolumeBindingWaitForFirstConsumer)
	obj.AllowVolumeExpansion = new(false)
	obj.AllowedTopologies = []corev1.TopologySelectorTerm{
		{MatchLabelExpressions: []corev1.TopologySelectorLabelRequirement{
			{Key: "previous", Values: []string{"unused"}},
		}},
		{MatchLabelExpressions: []corev1.TopologySelectorLabelRequirement{
			{Key: "region", Values: []string{"z", "a", "z"}},
			{Key: "zone", Values: []string{"y", "b", "y"}},
		}},
		{},
	}
	c, calls := storageAPI(t, func(w http.ResponseWriter, _ *http.Request) {
		if obj.AllowedTopologies != nil && len(obj.AllowedTopologies) == 0 {
			response(t, w, struct {
				*storagev1.StorageClass
				Topologies []corev1.TopologySelectorTerm `json:"allowedTopologies"`
			}{obj, obj.AllowedTopologies})
			return
		}
		response(t, w, obj)
	})
	p := savedClass(c)
	p.Outputs.Metadata.Labels = map[string]string{
		"internal.kubernetes.io/tracked": "old", "example.org/filtered-tracked": "old",
		"example.org/missing": "gone",
	}
	p.Outputs.Metadata.Annotations = map[string]string{"internal.kubernetes.io/tracked": "old"}
	r := p.Inputs
	r.IgnoreLabels = &[]string{"filtered", "["}
	r.IgnoreAnnotations = &[]string{"kubernetes.io/name"}
	got, err := r.Read(t.Context(), c, p)
	require.NoError(t, err)
	require.Equal(t, &svc.StorageClassResourceOutput{
		Server: *c.Server, APIVersion: "storage.k8s.io/v1", Kind: "StorageClass",
		Metadata: svc.StorageClassMetadataOutput{
			Name: "example", UID: "uid-1",
			Labels: map[string]string{
				"internal.kubernetes.io/tracked":     "live",
				"example.org/filtered-tracked":       "live",
				"app.kubernetes.io/name":             "visible",
				"service.beta.kubernetes.io/example": "visible",
				"example.org/remote":                 "visible",
			},
			Annotations: map[string]string{
				"internal.kubernetes.io/tracked": "live", "example.org/remote": "visible",
				"service.beta.kubernetes.io/example": "visible",
			},
		},
		Provisioner: "edited.example/provisioner",
		Parameters:  map[string]string{"present": "", "new": "live"}, ReclaimPolicy: "Retain",
		VolumeBindingMode: "WaitForFirstConsumer", AllowVolumeExpansion: false,
		MountOptions: []string{"a", "z"},
		AllowedTopologies: []svc.StorageClassTopologyTermOutput{{
			MatchLabelExpressions: []svc.StorageClassTopologyExpressionOutput{
				{Key: "region", Values: []string{"a", "z"}},
				{Key: "zone", Values: []string{"b", "y"}},
			},
		}},
	}, got)
	p.Outputs = got
	obj.Provisioner = "second.example/provisioner"
	obj.Parameters, obj.MountOptions, obj.ReclaimPolicy = nil, nil, nil
	obj.VolumeBindingMode, obj.AllowVolumeExpansion, obj.AllowedTopologies = nil, nil, nil
	expected := *got
	expected.Provisioner = obj.Provisioner
	expected.Parameters = map[string]string{}
	expected.MountOptions, expected.ReclaimPolicy = []string{}, ""
	got, err = r.Read(t.Context(), c, p)
	require.NoError(t, err)
	require.Equal(t, &expected, got)
	obj.AllowedTopologies = []corev1.TopologySelectorTerm{}
	got, err = r.Read(t.Context(), c, p)
	require.NoError(t, err)
	require.Equal(t, []svc.StorageClassTopologyTermOutput{{
		MatchLabelExpressions: []svc.StorageClassTopologyExpressionOutput{},
	}}, got.AllowedTopologies)
	require.Equal(t, []request{
		{method: "GET", path: classPath + "/example"},
		{method: "GET", path: classPath + "/example"},
		{method: "GET", path: classPath + "/example"},
	}, *calls)
}

func patchClass(t *testing.T, body []byte, obj *storagev1.StorageClass) error {
	t.Helper()
	patch, err := jsonpatch.DecodePatch(body)
	if err != nil {
		return err
	}
	original, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	updated, err := patch.Apply(original)
	if err != nil {
		return err
	}
	*obj = storagev1.StorageClass{}
	return json.Unmarshal(updated, obj)
}

func TestStorageClassUpdatePatch(t *testing.T) {
	obj := liveClass()
	obj.Labels = map[string]string{"internal.kubernetes.io/hidden": "pruned"}
	obj.Annotations = map[string]string{
		"internal.kubernetes.io/hidden": "retained", "example.com/old": "remove",
		"example.com/key": "drifted",
	}
	var reject bool
	c, calls := storageAPI(t, func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPatch {
			if reject {
				failure(t, w, http.StatusUnprocessableEntity, metav1.StatusReasonInvalid)
				return
			}
			body, err := io.ReadAll(req.Body)
			if err == nil {
				err = patchClass(t, body, obj)
			}
			if err != nil {
				t.Error(err)
				failure(t, w, http.StatusUnprocessableEntity, metav1.StatusReasonInvalid)
				return
			}
		}
		response(t, w, obj)
	})
	p := savedClass(c)
	p.Outputs.Metadata.Annotations = map[string]string{"example.com/key": "desired"}
	r := p.Inputs
	var err error
	p.Observed, err = r.Read(t.Context(), c, p)
	require.NoError(t, err)
	r.AllowVolumeExpansion = new(false)
	r.Metadata.Labels = &map[string]string{"example.com/key": "first"}
	r.Metadata.Annotations = &map[string]string{"example.com/key": "desired"}
	got, err := r.Update(t.Context(), c, p)
	require.NoError(t, err)
	require.Equal(t, "uid-1", got.Metadata.UID)
	require.False(t, got.AllowVolumeExpansion)
	require.Equal(t, map[string]string{"example.com/key": "first"}, obj.Labels)
	require.Equal(t, map[string]string{
		"example.com/key": "desired", "internal.kubernetes.io/hidden": "retained",
	}, obj.Annotations)
	require.JSONEq(t, `[
		{"op":"test","path":"/metadata/uid","value":"uid-1"},
		{"op":"replace","path":"/metadata/annotations/example.com~1key","value":"desired"},
		{"op":"remove","path":"/metadata/annotations/example.com~1old"},
		{"op":"add","path":"/metadata/labels","value":{"example.com/key":"first"}},
		{"op":"replace","path":"/allowVolumeExpansion","value":false}
	]`, (*calls)[1].body)
	p.Inputs, p.Outputs, p.Observed = r, got, nil
	r.Metadata.Annotations, r.AllowVolumeExpansion = nil, nil
	got, err = r.Update(t.Context(), c, p)
	require.NoError(t, err)
	require.Equal(t, "uid-1", got.Metadata.UID)
	require.True(t, got.AllowVolumeExpansion)
	require.Equal(t, map[string]string{"internal.kubernetes.io/hidden": "retained"}, obj.Annotations)
	require.JSONEq(t, `[
		{"op":"test","path":"/metadata/uid","value":"uid-1"},
		{"op":"remove","path":"/metadata/annotations/example.com~1key"},
		{"op":"replace","path":"/allowVolumeExpansion","value":true}
	]`, (*calls)[3].body)
	p.Inputs, p.Outputs = r, got
	r.AllowVolumeExpansion, reject = new(false), true
	_, err = r.Update(t.Context(), c, p)
	require.True(t, apierrors.IsInvalid(err), "%v", err)
	require.JSONEq(t, `[
		{"op":"test","path":"/metadata/uid","value":"uid-1"},
		{"op":"replace","path":"/allowVolumeExpansion","value":false}
	]`, (*calls)[5].body)
	require.Equal(t, []request{
		{method: "GET", path: classPath + "/example"},
		{method: "PATCH", path: classPath + "/example", body: (*calls)[1].body},
		{method: "GET", path: classPath + "/example"},
		{method: "PATCH", path: classPath + "/example", body: (*calls)[3].body},
		{method: "GET", path: classPath + "/example"},
		{method: "PATCH", path: classPath + "/example", body: (*calls)[5].body},
	}, *calls)
}

func TestStorageClassUpdateExpansionRefresh(t *testing.T) {
	for _, tc := range []struct {
		name     string
		previous bool
		desired  *bool
		response *bool
		patch    string
		want     bool
	}{
		{
			name: "disable when omitted", previous: true, desired: new(false),
			patch: `,{"op":"replace","path":"/allowVolumeExpansion","value":false}`,
			want:  false,
		},
		{
			name: "restore default when omitted", previous: false,
			patch: `,{"op":"replace","path":"/allowVolumeExpansion","value":true}`,
			want:  true,
		},
		{
			name: "response true takes precedence", previous: true, desired: new(false),
			response: new(true),
			patch:    `,{"op":"replace","path":"/allowVolumeExpansion","value":false}`,
			want:     true,
		},
		{
			name: "response false takes precedence", previous: false,
			response: new(false),
			patch:    `,{"op":"replace","path":"/allowVolumeExpansion","value":true}`,
			want:     false,
		},
		{
			name:     "retain previous when omitted without expansion patch",
			previous: false, desired: new(false), want: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obj := liveClass()
			obj.AllowVolumeExpansion = new(tc.previous)
			c, calls := storageAPI(t, func(w http.ResponseWriter, req *http.Request) {
				if req.Method == http.MethodPatch {
					body, err := io.ReadAll(req.Body)
					if err == nil {
						err = patchClass(t, body, obj)
					}
					if err != nil {
						t.Error(err)
						failure(t, w, http.StatusUnprocessableEntity, metav1.StatusReasonInvalid)
						return
					}
					response(t, w, obj)
					return
				}
				observed := obj.DeepCopy()
				observed.AllowVolumeExpansion = tc.response
				observed.VolumeBindingMode, observed.AllowedTopologies = nil, nil
				response(t, w, observed)
			})
			p := savedClass(c)
			p.Outputs.AllowVolumeExpansion = !tc.previous
			p.Outputs.VolumeBindingMode = "WaitForFirstConsumer"
			p.Outputs.AllowedTopologies = []svc.StorageClassTopologyTermOutput{{
				MatchLabelExpressions: []svc.StorageClassTopologyExpressionOutput{},
			}}
			observed := *p.Outputs
			observed.AllowVolumeExpansion = tc.previous
			p.Observed = &observed

			r := p.Inputs
			r.AllowVolumeExpansion = tc.desired
			r.ReclaimPolicy = new("Retain")
			got, err := r.Update(t.Context(), c, p)
			require.NoError(t, err)
			require.Equal(t, []request{
				{method: "PATCH", path: classPath + "/example",
					body: `[{"op":"test","path":"/metadata/uid","value":"uid-1"}` + tc.patch + "]"},
				{method: "GET", path: classPath + "/example"},
			}, *calls)
			require.Equal(t, tc.want, got.AllowVolumeExpansion)
			require.Equal(t, observed.VolumeBindingMode, got.VolumeBindingMode)
			require.Equal(t, observed.AllowedTopologies, got.AllowedTopologies)
			require.Equal(t, "uid-1", got.Metadata.UID)
		})
	}
}

func TestStorageClassDeleteWait(t *testing.T) {
	for _, tc := range []struct {
		name         string
		deleteCode   int
		observations []int
		uid          types.UID
		cancel       bool
		check        func(*testing.T, error)
	}{
		{"wait", 200, []int{200, 404}, "uid-1", false,
			func(t *testing.T, err error) { require.NoError(t, err) }},
		{"missing", 404, nil, "", false,
			func(t *testing.T, err error) { require.NoError(t, err) }},
		{"successor", 200, []int{200}, "other", false,
			func(t *testing.T, err error) { require.NoError(t, err) }},
		{"forbidden delete", 403, nil, "", false,
			func(t *testing.T, err error) { require.True(t, apierrors.IsForbidden(err), "%v", err) }},
		{"forbidden poll", 200, []int{403}, "", false,
			func(t *testing.T, err error) { require.True(t, apierrors.IsForbidden(err), "%v", err) }},
		{"canceled", 200, []int{200}, "uid-1", true,
			func(t *testing.T, err error) { require.ErrorIs(t, err, context.Canceled) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			reads := 0
			c, calls := storageAPI(t, func(w http.ResponseWriter, req *http.Request) {
				code := tc.deleteCode
				if req.Method == http.MethodGet {
					if reads >= len(tc.observations) {
						t.Error("unexpected GET")
						w.WriteHeader(500)
						return
					}
					code = tc.observations[reads]
					reads++
				}
				switch code {
				case 404:
					failure(t, w, code, metav1.StatusReasonNotFound)
				case 403:
					failure(t, w, code, metav1.StatusReasonForbidden)
				default:
					if req.Method == http.MethodDelete {
						response(t, w, metav1.Status{Status: "Success"})
						return
					}
					obj := liveClass()
					obj.UID = tc.uid
					response(t, w, obj)
					if tc.cancel {
						cancel()
					}
				}
			})
			p := savedClass(c)
			err := p.Inputs.Delete(ctx, c, p)
			tc.check(t, err)
			require.JSONEq(t, `{"kind":"DeleteOptions","apiVersion":"storage.k8s.io/v1",
				"preconditions":{"uid":"uid-1"}}`, (*calls)[0].body)
			want := []request{{method: "DELETE", path: classPath + "/example", body: (*calls)[0].body}}
			for range tc.observations {
				want = append(want, request{method: "GET", path: classPath + "/example"})
			}
			require.Equal(t, want, *calls)
		})
	}
}

func TestStorageClassWriteRefreshFailure(t *testing.T) {
	for _, tc := range []struct {
		name      string
		operation string
		code      int
		reason    metav1.StatusReason
		check     func(error) bool
	}{
		{"already exists", "POST", 409, metav1.StatusReasonAlreadyExists, apierrors.IsAlreadyExists},
		{"disappears after create", "POST", 404, metav1.StatusReasonNotFound, apierrors.IsNotFound},
		{"disappears after patch", "PATCH", 404, metav1.StatusReasonNotFound, apierrors.IsNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obj := liveClass()
			c, calls := storageAPI(t, func(w http.ResponseWriter, req *http.Request) {
				switch {
				case req.Method == http.MethodGet || tc.code == http.StatusConflict:
					failure(t, w, tc.code, tc.reason)
				default:
					response(t, w, obj)
				}
			})
			p := savedClass(c)
			r := p.Inputs
			var out *svc.StorageClassResourceOutput
			var err error
			if tc.operation == http.MethodPatch {
				r.AllowVolumeExpansion = new(false)
				out, err = r.Update(t.Context(), c, p)
			} else {
				out, err = r.Create(t.Context(), c)
			}
			require.Nil(t, out)
			require.True(t, tc.check(err), "%v", err)
			require.NotErrorIs(t, err, runtime.ErrNotFound)
			path := classPath
			if tc.operation == http.MethodPatch {
				path += "/example"
			}
			want := []request{{method: tc.operation, path: path, body: (*calls)[0].body}}
			if tc.code != http.StatusConflict {
				want = append(want, request{method: "GET", path: classPath + "/example"})
			}
			require.Equal(t, want, *calls)
		})
	}
}

func TestStorageClassReadFailures(t *testing.T) {
	for _, tc := range []struct {
		code   int
		reason metav1.StatusReason
		check  func(error) bool
	}{
		{404, metav1.StatusReasonNotFound, func(err error) bool {
			return errors.Is(err, runtime.ErrNotFound)
		}},
		{401, metav1.StatusReasonUnauthorized, apierrors.IsUnauthorized},
		{403, metav1.StatusReasonForbidden, apierrors.IsForbidden},
		{500, metav1.StatusReasonInternalError, apierrors.IsInternalError},
	} {
		t.Run(string(tc.reason), func(t *testing.T) {
			c, calls := storageAPI(t, func(w http.ResponseWriter, _ *http.Request) {
				failure(t, w, tc.code, tc.reason)
			})
			p := savedClass(c)
			out, err := p.Inputs.Read(t.Context(), c, p)
			require.Nil(t, out)
			require.True(t, tc.check(err), "%v", err)
			require.Equal(t, []request{{method: "GET", path: classPath + "/example"}}, *calls)
		})
	}
}

func TestStorageClassPostCreateProjectionFallback(t *testing.T) {
	obj := liveClass()
	obj.Labels = map[string]string{
		"internal.kubernetes.io/tracked": "normalized", "internal.kubernetes.io/other": "hidden",
	}
	obj.AllowVolumeExpansion, obj.ReclaimPolicy, obj.VolumeBindingMode = nil, nil, nil
	c, calls := storageAPI(t, func(w http.ResponseWriter, _ *http.Request) { response(t, w, obj) })
	r := savedClass(c).Inputs
	r.AllowVolumeExpansion = new(false)
	r.VolumeBindingMode = new("WaitForFirstConsumer")
	r.ReclaimPolicy = new("Retain")
	r.Metadata.Labels = &map[string]string{"internal.kubernetes.io/tracked": "desired"}
	r.AllowedTopologies = &[]svc.StorageClassTopologyTerm{{}}
	got, err := r.Create(t.Context(), c)
	require.NoError(t, err)
	require.Equal(t, &svc.StorageClassResourceOutput{
		Server: *c.Server, APIVersion: "storage.k8s.io/v1", Kind: "StorageClass",
		Metadata: svc.StorageClassMetadataOutput{
			Name: "example", UID: "uid-1", Annotations: map[string]string{},
			Labels: map[string]string{"internal.kubernetes.io/tracked": "normalized"},
		},
		Provisioner: r.Provisioner, Parameters: map[string]string{}, MountOptions: []string{},
		VolumeBindingMode: "WaitForFirstConsumer", AllowVolumeExpansion: false,
		AllowedTopologies: []svc.StorageClassTopologyTermOutput{{
			MatchLabelExpressions: []svc.StorageClassTopologyExpressionOutput{},
		}},
	}, got)
	require.Equal(t, []request{
		{method: "POST", path: classPath, body: (*calls)[0].body},
		{method: "GET", path: classPath + "/example"},
	}, *calls)
}

func TestStorageClassSavedIdentityGuards(t *testing.T) {
	obj := liveClass()
	obj.UID = "successor"
	saved, calls := storageAPI(t, func(w http.ResponseWriter, req *http.Request) {
		switch req.Method {
		case http.MethodGet:
			response(t, w, obj)
		case http.MethodPatch:
			body, err := io.ReadAll(req.Body)
			if err == nil {
				err = patchClass(t, body, obj)
			}
			if err == nil {
				t.Error("patch changed successor")
				response(t, w, obj)
				return
			}
			failure(t, w, http.StatusConflict, metav1.StatusReasonConflict)
		case http.MethodDelete:
			var opts metav1.DeleteOptions
			if err := json.NewDecoder(req.Body).Decode(&opts); err != nil {
				t.Error(err)
			}
			if opts.Preconditions == nil || opts.Preconditions.UID == nil ||
				*opts.Preconditions.UID == obj.UID {
				t.Error("delete used successor identity")
				response(t, w, metav1.Status{Status: "Success"})
				return
			}
			failure(t, w, http.StatusConflict, metav1.StatusReasonConflict)
		}
	})
	current, wrongCalls := storageAPI(t, func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected request to new server: %s %s", req.Method, req.URL.Path)
		w.WriteHeader(http.StatusTeapot)
	})
	current.Token = new("updated-credentials")
	p := savedClass(saved)
	r := p.Inputs
	out, err := r.Read(t.Context(), current, p)
	require.Nil(t, out)
	require.ErrorContains(t, err, "UID changed from uid-1 to successor")

	r.AllowVolumeExpansion = new(false)
	out, err = r.Update(t.Context(), current, p)
	require.Nil(t, out)
	require.True(t, apierrors.IsConflict(err), "%v", err)

	err = r.Delete(t.Context(), current, p)
	require.True(t, apierrors.IsConflict(err), "%v", err)
	require.Equal(t, []request{
		{method: "GET", path: classPath + "/example", token: "Bearer updated-credentials"},
		{method: "PATCH", path: classPath + "/example", token: "Bearer updated-credentials",
			body: `[{"op":"test","path":"/metadata/uid","value":"uid-1"},` +
				`{"op":"replace","path":"/allowVolumeExpansion","value":false}]`},
		{method: "DELETE", path: classPath + "/example", token: "Bearer updated-credentials",
			body: (*calls)[2].body},
	}, *calls)
	require.JSONEq(t, `{"kind":"DeleteOptions","apiVersion":"storage.k8s.io/v1",
		"preconditions":{"uid":"uid-1"}}`, (*calls)[2].body)
	require.Equal(t, liveClass().AllowVolumeExpansion, obj.AllowVolumeExpansion)
	require.Equal(t, types.UID("successor"), obj.UID)
	require.Empty(t, *wrongCalls)
}

func TestStorageClassDirectUpdateRejectsReplacement(t *testing.T) {
	c, calls := storageAPI(t, func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected %s %s", req.Method, req.URL.Path)
		w.WriteHeader(http.StatusTeapot)
	})
	p := savedClass(c)
	r := p.Inputs
	r.Provisioner = "changed"
	_, err := r.Update(t.Context(), c, p)
	require.ErrorContains(t, err, "replacement is required")
	r = p.Inputs
	observed := *p.Outputs
	observed.MountOptions = []string{"out-of-band"}
	p.Observed = &observed
	_, err = r.Update(t.Context(), c, p)
	require.ErrorContains(t, err, "replacement is required")
	p.Configuration, p.Observed = c, nil
	changed := *c
	changed.CurrentContext = new("other")
	_, err = r.Update(t.Context(), &changed, p)
	require.ErrorContains(t, err, "replacement is required")
	require.Empty(t, *calls)
}
