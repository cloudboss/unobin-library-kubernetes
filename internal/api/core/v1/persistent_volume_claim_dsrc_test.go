package v1_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	config "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	svc "github.com/cloudboss/unobin-library-kubernetes/internal/api/core/v1"
)

const pvcLookupRequest = "GET /api/v1/namespaces/default/persistentvolumeclaims/lookup"

type pvcLookupAPI struct {
	server *httptest.Server
	mu     sync.Mutex
	calls  []string
	status int
	body   any
}

func newPVCLookupAPI(t *testing.T) *pvcLookupAPI {
	t.Helper()
	api := &pvcLookupAPI{}
	api.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		api.mu.Lock()
		defer api.mu.Unlock()
		api.calls = append(api.calls, req.Method+" "+req.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(api.status)
		if raw, ok := api.body.(string); ok {
			_, _ = w.Write([]byte(raw))
			return
		}
		if err := json.NewEncoder(w).Encode(api.body); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(api.server.Close)
	api.respond(http.StatusOK, &corev1.PersistentVolumeClaim{})
	return api
}

func (api *pvcLookupAPI) respond(status int, body any) {
	api.mu.Lock()
	defer api.mu.Unlock()
	api.status, api.body = status, body
}

func (api *pvcLookupAPI) requests() []string {
	api.mu.Lock()
	defer api.mu.Unlock()
	return append([]string{}, api.calls...)
}

func pvcLookup() *svc.PersistentVolumeClaimDataSource {
	return &svc.PersistentVolumeClaimDataSource{
		Metadata: svc.PersistentVolumeClaimLookupMetadata{Name: new("lookup")},
	}
}

func TestPVCInfoLookupScope(t *testing.T) {
	for _, tc := range []struct {
		name      string
		namespace *string
		request   string
		wantError string
	}{
		{name: "default", request: pvcLookupRequest},
		{name: "explicit", namespace: new("selected"),
			request: "GET /api/v1/namespaces/selected/persistentvolumeclaims/lookup"},
		{name: "unscoped", namespace: new(""),
			request: "GET /api/v1/persistentvolumeclaims/lookup"},
		{name: "invalid path", namespace: new("bad/name"), wantError: "invalid namespace"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newPVCLookupAPI(t)
			lookup := pvcLookup()
			lookup.Metadata.Namespace = tc.namespace
			lookup.Metadata.Annotations = &map[string]string{"EXAMPLE.COM/Lookup": "ignored!"}
			lookup.Metadata.Labels = &map[string]string{"example.com/Lookup": "ignored"}
			_, err := lookup.Read(t.Context(), &config.Configuration{
				Server: &api.server.URL, Namespace: new("elsewhere"),
			})
			if tc.wantError != "" {
				require.ErrorContains(t, err, tc.wantError)
				require.Empty(t, api.requests())
				return
			}
			require.NoError(t, err)
			require.Equal(t, []string{tc.request}, api.requests())
		})
	}
}

func TestPVCInfoLiveAndMissing(t *testing.T) {
	api := newPVCLookupAPI(t)
	claim := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name: "live", Namespace: "actual", GenerateName: "generated-", Generation: 9,
			ResourceVersion: "12", UID: "live-uid",
			Annotations: map[string]string{"pv.kubernetes.io/bind-completed": "yes"},
			Labels:      map[string]string{"kubernetes.io/metadata.name": "actual"},
		},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{"ReadWriteOnce", "a-custom", "a-custom"},
			Resources: corev1.VolumeResourceRequirements{
				Limits: corev1.ResourceList{"vendor.test/other": resource.MustParse("0")},
				Requests: corev1.ResourceList{
					"storage": resource.MustParse("1536Mi"), "vendor.test/fast": resource.MustParse("12"),
				},
			},
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{"app": "test"},
				MatchExpressions: []metav1.LabelSelectorRequirement{
					{Key: "rack", Operator: "In", Values: []string{"z", "a", "a"}},
					{Key: "disk", Operator: "Exists"},
					{Key: "rack", Operator: "In", Values: []string{"z", "a", "a"}},
				},
			},
			VolumeName: "bound", VolumeMode: new(corev1.PersistentVolumeBlock),
			StorageClassName: new("fast"),
			DataSource:       &corev1.TypedLocalObjectReference{Kind: "ignored"},
		},
		Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending},
	}
	body, err := json.Marshal(claim)
	require.NoError(t, err)
	require.Contains(t, string(body), `"1536Mi"`)
	api.respond(http.StatusOK, strings.Replace(string(body), `"1536Mi"`, `"1.5Gi"`, 1))
	lookup := pvcLookup()
	annotations := map[string]string{"İ.COM/Key": "configured value!"}
	labels := map[string]string{"example.com/Key": ""}
	lookup.Metadata.Annotations, lookup.Metadata.Labels = &annotations, &labels
	cfg := &config.Configuration{Server: &api.server.URL}
	out, err := lookup.Read(t.Context(), cfg)
	require.NoError(t, err)
	expression := svc.PersistentVolumeClaimExpression{
		Key: new("rack"), Operator: new("In"), Values: &[]string{"a", "z"},
	}
	require.Equal(t, &svc.PersistentVolumeClaimDataSourceOutput{
		Metadata: svc.PersistentVolumeClaimLookupMetadataOutput{
			Name: "live", Namespace: "actual", GenerateName: "generated-", Generation: 9,
			ResourceVersion: "12", UID: "live-uid",
			Annotations: map[string]string{"pv.kubernetes.io/bind-completed": "yes"},
			Labels:      map[string]string{"kubernetes.io/metadata.name": "actual"},
		},
		Spec: &svc.PersistentVolumeClaimSpecOutput{
			AccessModes: []string{"ReadWriteOnce", "a-custom"},
			Resources: svc.PersistentVolumeClaimResourcesOutput{
				Limits:   map[string]string{"vendor.test/other": "0"},
				Requests: map[string]string{"storage": "1536Mi", "vendor.test/fast": "12"},
			},
			Selector: &svc.PersistentVolumeClaimSelector{
				MatchLabels: &map[string]string{"app": "test"},
				MatchExpressions: &[]svc.PersistentVolumeClaimExpression{
					expression, {Key: new("disk"), Operator: new("Exists"), Values: &[]string{}},
					expression,
				},
			},
			VolumeName: "bound", VolumeMode: "Block", StorageClassName: "fast",
		},
	}, out)
	require.Equal(t, []string{pvcLookupRequest}, api.requests())

	api.respond(http.StatusNotFound, metav1.Status{
		Reason: metav1.StatusReasonNotFound, Code: http.StatusNotFound,
	})
	missing, err := lookup.Read(t.Context(), cfg)
	require.NoError(t, err)
	annotations["İ.COM/Key"], labels["example.com/Key"] = "modified", "modified"
	require.Equal(t, &svc.PersistentVolumeClaimDataSourceOutput{
		Metadata: svc.PersistentVolumeClaimLookupMetadataOutput{
			Name: "lookup", Namespace: "default",
			Annotations: map[string]string{"İ.COM/Key": "configured value!"},
			Labels:      map[string]string{"example.com/Key": ""},
		},
	}, missing)
	missing, err = pvcLookup().Read(t.Context(), cfg)
	require.NoError(t, err)
	require.Equal(t, &svc.PersistentVolumeClaimDataSourceOutput{
		Metadata: svc.PersistentVolumeClaimLookupMetadataOutput{
			Name: "lookup", Namespace: "default", Annotations: map[string]string{},
			Labels: map[string]string{},
		},
	}, missing)
	require.Equal(t, []string{pvcLookupRequest, pvcLookupRequest, pvcLookupRequest}, api.requests())
}

func TestPVCInfoSparseClaim(t *testing.T) {
	api := newPVCLookupAPI(t)
	cfg := &config.Configuration{Server: &api.server.URL}
	obj := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "lookup", Namespace: "default"},
		Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending},
	}
	want := &svc.PersistentVolumeClaimDataSourceOutput{
		Metadata: svc.PersistentVolumeClaimLookupMetadataOutput{
			Name: "lookup", Namespace: "default", Annotations: map[string]string{},
			Labels: map[string]string{},
		},
		Spec: &svc.PersistentVolumeClaimSpecOutput{
			AccessModes: []string{},
			Resources: svc.PersistentVolumeClaimResourcesOutput{
				Limits: map[string]string{}, Requests: map[string]string{},
			},
		},
	}
	api.respond(http.StatusOK, obj)
	out, err := pvcLookup().Read(t.Context(), cfg)
	require.NoError(t, err)
	require.Equal(t, want, out)
	require.Equal(t, []string{pvcLookupRequest}, api.requests())

	obj.Spec.Selector = &metav1.LabelSelector{}
	obj.Spec.StorageClassName = new("")
	obj.Spec.VolumeMode = new(corev1.PersistentVolumeFilesystem)
	want.Spec.Selector = &svc.PersistentVolumeClaimSelector{
		MatchLabels: &map[string]string{}, MatchExpressions: &[]svc.PersistentVolumeClaimExpression{},
	}
	want.Spec.VolumeMode = "Filesystem"
	api.respond(http.StatusOK, obj)
	out, err = pvcLookup().Read(t.Context(), cfg)
	require.NoError(t, err)
	require.Equal(t, want, out)
	require.Equal(t, []string{pvcLookupRequest, pvcLookupRequest}, api.requests())
}

func TestPVCInfoReadFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   any
	}{
		{"forbidden", http.StatusForbidden, metav1.Status{
			Reason: metav1.StatusReasonForbidden, Code: http.StatusForbidden,
		}},
		{"server error", http.StatusInternalServerError, metav1.Status{
			Reason: metav1.StatusReasonInternalError, Code: http.StatusInternalServerError,
		}},
		{"malformed", http.StatusOK, "{broken"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newPVCLookupAPI(t)
			api.respond(tc.status, tc.body)
			out, err := pvcLookup().Read(t.Context(), &config.Configuration{Server: &api.server.URL})
			require.ErrorContains(t, err, "get PersistentVolumeClaim default/lookup")
			require.Nil(t, out)
			if status, ok := tc.body.(metav1.Status); ok {
				require.Equal(t, status.Reason, apierrors.ReasonForError(err))
			}
			require.Equal(t, []string{pvcLookupRequest}, api.requests())
		})
	}

	api := newPVCLookupAPI(t)
	cfg := &config.Configuration{Server: &api.server.URL}
	out, err := (&svc.PersistentVolumeClaimDataSource{}).Read(t.Context(), cfg)
	require.ErrorContains(t, err, "resource name may not be empty")
	require.Nil(t, out)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	out, err = pvcLookup().Read(ctx, cfg)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, out)

	ctx, cancel = context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	out, err = pvcLookup().Read(ctx, cfg)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Nil(t, out)

	invalidConfig := &config.Configuration{
		Server: &api.server.URL, CertificateAuthorityData: new("invalid!"),
	}
	out, err = pvcLookup().Read(t.Context(), invalidConfig)
	require.ErrorContains(t, err, "decode certificate-authority-data")
	require.Nil(t, out)
	require.Empty(t, api.requests())

	api.server.Close()
	out, err = pvcLookup().Read(t.Context(), cfg)
	require.ErrorContains(t, err, "get PersistentVolumeClaim default/lookup")
	require.Nil(t, out)
	require.Empty(t, api.requests())
}
