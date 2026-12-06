package v1_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	certv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	config "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	svc "github.com/cloudboss/unobin-library-kubernetes/internal/api/certificates/v1"
)

const (
	csrPath    = "/apis/certificates.k8s.io/v1/certificatesigningrequests"
	csrItem    = csrPath + "/actual"
	requestPEM = "-----BEGIN CERTIFICATE REQUEST-----\nc3ludGhldGlj\n" +
		"-----END CERTIFICATE REQUEST-----\n"
	certPEM = "-----BEGIN CERTIFICATE-----\nZmlyc3Q=\n-----END CERTIFICATE-----\n" +
		"-----BEGIN CERTIFICATE-----\nc2Vjb25k\n-----END CERTIFICATE-----\n"
)

type csrCall struct {
	Method string
	Path   string
	Body   []byte
}

type csrResponse struct {
	csrCall
	status int
	reply  any
}

func scriptedCSR(t *testing.T, steps []csrResponse) *config.Configuration {
	t.Helper()
	var mu sync.Mutex
	var calls []csrCall
	c := csrServer(t, func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		body, err := io.ReadAll(req.Body)
		if !assert.NoError(t, err) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		index := len(calls)
		calls = append(calls, csrCall{req.Method, req.URL.Path, body})
		if index >= len(steps) {
			w.WriteHeader(http.StatusTeapot)
			return
		}
		step := steps[index]
		if step.status != 0 {
			w.WriteHeader(step.status)
		}
		if step.reply != nil {
			assert.NoError(t, json.NewEncoder(w).Encode(step.reply))
		}
	})
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		var expected, actual []string
		for _, step := range steps {
			expected = append(expected, step.Method+" "+step.Path)
		}
		for _, call := range calls {
			actual = append(actual, call.Method+" "+call.Path)
		}
		if assert.Equal(t, expected, actual) {
			for i, step := range steps {
				if step.Body == nil {
					assert.Empty(t, calls[i].Body, "call %d", i)
					continue
				}
				assert.JSONEq(t, string(step.Body), string(calls[i].Body), "call %d", i)
			}
		}
	})
	return c
}

func csrServer(t *testing.T, handler http.HandlerFunc) *config.Configuration {
	t.Helper()
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "missing"))
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		handler(w, req)
	}))
	t.Cleanup(server.Close)
	return &config.Configuration{Server: &server.URL, InsecureSkipTLSVerify: new(true)}
}

func csrJSON(t *testing.T, value any) []byte {
	t.Helper()
	body, err := json.Marshal(value)
	require.NoError(t, err)
	return body
}

func csrFailure(call csrCall, code int, reason metav1.StatusReason) csrResponse {
	return csrResponse{
		csrCall: call, status: code,
		reply: metav1.Status{Status: "Failure", Code: int32(code), Reason: reason},
	}
}

func basicCSR() *svc.CertificateSigningRequestResource {
	return &svc.CertificateSigningRequestResource{
		Metadata: svc.CertificateSigningRequestMetadata{Name: new("actual")},
		Spec: svc.CertificateSigningRequestSpec{
			Request: requestPEM, SignerName: "example.test/test-signer",
		},
	}
}

func expectedCSR() *certv1.CertificateSigningRequest {
	return &certv1.CertificateSigningRequest{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "certificates.k8s.io/v1", Kind: "CertificateSigningRequest",
		},
		ObjectMeta: metav1.ObjectMeta{Name: "actual"},
		Spec: certv1.CertificateSigningRequestSpec{
			Request: []byte(requestPEM), SignerName: "example.test/test-signer",
		},
	}
}

func createdCSR() *certv1.CertificateSigningRequest {
	obj := expectedCSR()
	obj.UID = "issued-uid"
	obj.ResourceVersion = "1"
	obj.Spec.Username = "api-client"
	obj.Labels = map[string]string{"server-added": "true"}
	return obj
}

func csrPost(t *testing.T, obj *certv1.CertificateSigningRequest) csrCall {
	t.Helper()
	return csrCall{http.MethodPost, csrPath, csrJSON(t, obj)}
}

func csrGet(reply *certv1.CertificateSigningRequest) csrResponse {
	return csrResponse{csrCall: csrCall{Method: http.MethodGet, Path: csrItem}, reply: reply}
}

func csrDelete(t *testing.T) csrCall {
	t.Helper()
	return csrCall{http.MethodDelete, csrItem,
		csrJSON(t, &metav1.DeleteOptions{
			TypeMeta:      metav1.TypeMeta{APIVersion: "certificates.k8s.io/v1", Kind: "DeleteOptions"},
			Preconditions: &metav1.Preconditions{UID: new(createdCSR().UID)},
		}),
	}
}

func issuedCSR(certificate string) *certv1.CertificateSigningRequest {
	obj := createdCSR()
	obj.Status.Certificate = []byte(certificate)
	obj.Status.Conditions = []certv1.CertificateSigningRequestCondition{{
		Type: certv1.CertificateApproved, Status: corev1.ConditionFalse,
	}}
	return obj
}

func csrApproval(t *testing.T, observed *certv1.CertificateSigningRequest) csrCall {
	t.Helper()
	want := observed.DeepCopy()
	want.Status.Certificate = nil
	want.Status.Conditions = append(want.Status.Conditions, certv1.CertificateSigningRequestCondition{
		Type: certv1.CertificateApproved, Status: corev1.ConditionTrue,
		Reason:  "TerraformAutoApprove",
		Message: "This CertificateSigningRequest was auto-approved by Terraform",
	})
	return csrCall{http.MethodPut, csrItem + "/approval", csrJSON(t, want)}
}

func TestCertificateSigningRequestApprovalAndFinalGet(t *testing.T) {
	input := basicCSR()
	input.Metadata.Name = nil
	input.Metadata.GenerateName = new("fixture-")
	input.Metadata.Annotations = &map[string]string{"MIXED.EXAMPLE/Ready": "yes"}
	input.Metadata.Labels = &map[string]string{"empty": ""}
	request := expectedCSR()
	request.Name, request.GenerateName = "", "fixture-"
	request.Annotations = map[string]string{"MIXED.EXAMPLE/Ready": "yes"}
	request.Labels = map[string]string{"empty": ""}
	fetched := createdCSR()
	fetched.GenerateName = "fixture-"
	fetched.Status.Conditions = []certv1.CertificateSigningRequestCondition{{
		Type: certv1.CertificateFailed, Status: corev1.ConditionTrue, Reason: "external",
	}}
	fetched.Status.Certificate = []byte("must be cleared")
	final := createdCSR()
	final.Status.Certificate = []byte(certPEM)
	config := scriptedCSR(t, []csrResponse{
		{csrCall: csrPost(t, request), reply: createdCSR()},
		csrGet(fetched),
		{csrCall: csrApproval(t, fetched), reply: fetched},
		csrGet(issuedCSR("poll bytes")),
		csrGet(final),
		csrFailure(csrDelete(t), http.StatusForbidden, metav1.StatusReasonForbidden),
	})
	got, err := input.Create(t.Context(), config)
	require.NoError(t, err)
	require.Equal(t, &svc.CertificateSigningRequestResourceOutput{
		Server: *config.Server, APIVersion: "certificates.k8s.io/v1",
		Kind: "CertificateSigningRequest", Certificate: certPEM,
		Metadata: svc.CertificateSigningRequestMetadataOutput{
			Name: "actual", UID: "issued-uid", GenerateName: "fixture-",
			Annotations: map[string]string{"MIXED.EXAMPLE/Ready": "yes"},
			Labels:      map[string]string{"empty": ""},
		},
	}, got)
}

func TestCertificateSigningRequestExpirationAndUsages(t *testing.T) {
	for _, tc := range []struct {
		name           string
		expiration     *int64
		wantExpiration *int32
		usages         *[]string
		wantUsages     []certv1.KeyUsage
	}{
		{"omitted", nil, nil, nil, nil},
		{"zero", new(int64(0)), nil, &[]string{}, nil},
		{"negative", new(int64(-1)), nil, nil, nil},
		{"below-minimum", new(int64(599)), nil, nil, nil},
		{"minimum", new(int64(600)), new(int32(600)),
			&[]string{"digital signature", "client auth", "digital signature"},
			[]certv1.KeyUsage{"client auth", "digital signature"}},
		{"week", new(int64(604800)), new(int32(604800)),
			&[]string{"client auth", "digital signature"},
			[]certv1.KeyUsage{"client auth", "digital signature"}},
		{"narrowed", new(int64(2147483648)), new(int32(-2147483648)), nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := basicCSR()
			input.AutoApprove = new(false)
			input.Metadata.Labels = &map[string]string{}
			input.Metadata.Annotations = &map[string]string{}
			input.Spec.ExpirationSeconds, input.Spec.Usages = tc.expiration, tc.usages
			want := expectedCSR()
			want.Spec.ExpirationSeconds, want.Spec.Usages = tc.wantExpiration, tc.wantUsages
			c := scriptedCSR(t, []csrResponse{
				{csrCall: csrPost(t, want), reply: createdCSR()},
				csrGet(issuedCSR(certPEM)), csrGet(issuedCSR(certPEM)),
				{csrCall: csrDelete(t), reply: metav1.Status{Status: "Success"}},
			})
			got, err := input.Create(t.Context(), c)
			require.NoError(t, err)
			require.Equal(t, certPEM, got.Certificate)
		})
	}
}

func TestCertificateSigningRequestPostFailure(t *testing.T) {
	for _, tc := range []struct {
		name   string
		code   int
		reason metav1.StatusReason
		edit   func(*svc.CertificateSigningRequestResource, *certv1.CertificateSigningRequest)
	}{
		{"already-exists", http.StatusConflict, metav1.StatusReasonAlreadyExists, nil},
		{"request", http.StatusUnprocessableEntity, metav1.StatusReasonInvalid,
			func(r *svc.CertificateSigningRequestResource, w *certv1.CertificateSigningRequest) {
				r.Spec.Request = "malformed"
				w.Spec.Request = []byte("malformed")
			}},
		{"signer", http.StatusUnprocessableEntity, metav1.StatusReasonInvalid,
			func(r *svc.CertificateSigningRequestResource, w *certv1.CertificateSigningRequest) {
				r.Spec.SignerName, w.Spec.SignerName = "invalid", "invalid"
			}},
		{"usage", http.StatusUnprocessableEntity, metav1.StatusReasonInvalid,
			func(r *svc.CertificateSigningRequestResource, w *certv1.CertificateSigningRequest) {
				r.Spec.Usages = &[]string{"unsupported"}
				w.Spec.Usages = []certv1.KeyUsage{"unsupported"}
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, want := basicCSR(), expectedCSR()
			if tc.edit != nil {
				tc.edit(r, want)
			}
			c := scriptedCSR(t, []csrResponse{csrFailure(csrPost(t, want), tc.code, tc.reason)})
			out, err := r.Create(t.Context(), c)
			require.Equal(t, tc.reason, apierrors.ReasonForError(err))
			require.Nil(t, out)
		})
	}
}

func TestCertificateSigningRequestUIDProtection(t *testing.T) {
	for _, stage := range []string{"approval", "poll", "final"} {
		t.Run(stage, func(t *testing.T) {
			r := basicCSR()
			r.AutoApprove = new(stage == "approval")
			other := issuedCSR("successor certificate")
			other.UID = "different-uid"
			steps := []csrResponse{{csrCall: csrPost(t, expectedCSR()), reply: createdCSR()}}
			if stage == "final" {
				steps = append(steps, csrGet(issuedCSR(certPEM)))
			}
			steps = append(steps, csrGet(other),
				csrFailure(csrDelete(t), http.StatusConflict, metav1.StatusReasonConflict))
			out, err := r.Create(t.Context(), scriptedCSR(t, steps))
			require.ErrorContains(t, err, "UID changed from issued-uid to different-uid")
			require.Nil(t, out)
		})
	}
}

func TestCertificateSigningRequestApprovalRetries(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		conflicts               int
		getError, approvalError bool
	}{
		{name: "updated-version", conflicts: 1},
		{name: "exhausted", conflicts: 5},
		{name: "get-error", getError: true},
		{name: "approval-error", approvalError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := []csrResponse{{csrCall: csrPost(t, expectedCSR()), reply: createdCSR()}}
			for i := range tc.conflicts {
				obj := createdCSR()
				obj.ResourceVersion = fmt.Sprint(i + 1)
				steps = append(steps, csrGet(obj), csrFailure(csrApproval(t, obj),
					http.StatusConflict, metav1.StatusReasonConflict))
			}
			var reason metav1.StatusReason
			switch {
			case tc.conflicts == 5:
				reason = metav1.StatusReasonConflict
			case tc.getError:
				reason = metav1.StatusReasonForbidden
				steps = append(steps, csrFailure(csrGet(nil).csrCall, http.StatusForbidden, reason))
			case tc.approvalError:
				reason = metav1.StatusReasonInvalid
				obj := createdCSR()
				steps = append(steps, csrGet(obj), csrFailure(csrApproval(t, obj),
					http.StatusUnprocessableEntity, reason))
			default:
				obj := createdCSR()
				obj.ResourceVersion = "2"
				steps = append(steps, csrGet(obj), csrResponse{csrCall: csrApproval(t, obj), reply: obj},
					csrGet(issuedCSR(certPEM)), csrGet(issuedCSR(certPEM)))
			}
			steps = append(steps,
				csrFailure(csrDelete(t), http.StatusNotFound, metav1.StatusReasonNotFound))
			out, err := basicCSR().Create(t.Context(), scriptedCSR(t, steps))
			if reason != "" {
				require.Equal(t, reason, apierrors.ReasonForError(err))
				require.Nil(t, out)
				return
			}
			require.NoError(t, err)
			require.Equal(t, certPEM, out.Certificate)
		})
	}
}

func TestCertificateSigningRequestWaitsForApprovalAndCertificate(t *testing.T) {
	input := basicCSR()
	input.AutoApprove = new(false)
	withoutApproval := createdCSR()
	withoutApproval.Status.Certificate = []byte(certPEM)
	c := scriptedCSR(t, []csrResponse{
		{csrCall: csrPost(t, expectedCSR()), reply: createdCSR()},
		csrGet(createdCSR()),
		csrGet(issuedCSR("")),
		csrGet(withoutApproval),
		csrGet(issuedCSR(certPEM)),
		csrGet(issuedCSR(certPEM)),
		{csrCall: csrDelete(t), reply: metav1.Status{Status: "Success"}},
	})
	out, err := input.Create(t.Context(), c)
	require.NoError(t, err)
	require.Equal(t, certPEM, out.Certificate)
}

func TestCertificateSigningRequestGetFailure(t *testing.T) {
	for _, stage := range []string{"poll", "final"} {
		t.Run(stage, func(t *testing.T) {
			r := basicCSR()
			r.AutoApprove = new(false)
			steps := []csrResponse{{csrCall: csrPost(t, expectedCSR()), reply: createdCSR()}}
			if stage == "final" {
				steps = append(steps, csrGet(issuedCSR(certPEM)))
			}
			steps = append(steps,
				csrFailure(csrGet(nil).csrCall, http.StatusNotFound, metav1.StatusReasonNotFound),
				csrFailure(csrDelete(t), http.StatusForbidden, metav1.StatusReasonForbidden))
			out, err := r.Create(t.Context(), scriptedCSR(t, steps))
			require.ErrorContains(t, err, "wait for CertificateSigningRequest issuance")
			require.True(t, apierrors.IsNotFound(err), "%v", err)
			require.Nil(t, out)
		})
	}
}

func TestCertificateSigningRequestPendingAndCancellation(t *testing.T) {
	for _, condition := range []certv1.RequestConditionType{
		certv1.CertificateDenied, certv1.CertificateFailed, certv1.CertificateApproved,
	} {
		t.Run(string(condition), func(t *testing.T) {
			input := basicCSR()
			input.AutoApprove = new(false)
			input.CreateTimeout = new("175ms")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var mu sync.Mutex
			var calls []string
			c := csrServer(t, func(w http.ResponseWriter, req *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				calls = append(calls, req.Method+" "+req.URL.Path)
				obj := createdCSR()
				if req.Method == http.MethodGet {
					obj.Status.Conditions = []certv1.CertificateSigningRequestCondition{{
						Type: condition, Status: corev1.ConditionTrue,
					}}
					if condition == certv1.CertificateApproved {
						cancel()
					}
				}
				assert.NoError(t, json.NewEncoder(w).Encode(obj))
			})
			start := time.Now()
			out, err := input.Create(ctx, c)
			require.ErrorContains(t, err, "wait for CertificateSigningRequest issuance")
			if condition == certv1.CertificateApproved {
				require.ErrorIs(t, err, context.Canceled)
			} else {
				require.ErrorIs(t, err, context.DeadlineExceeded)
				require.GreaterOrEqual(t, time.Since(start), 175*time.Millisecond)
			}
			require.Nil(t, out)
			mu.Lock()
			defer mu.Unlock()
			require.GreaterOrEqual(t, len(calls), 2)
			require.Equal(t, "POST "+csrPath, calls[0])
			for _, call := range calls[1:] {
				require.Equal(t, "GET "+csrItem, call)
			}
		})
	}
}

func TestCertificateSigningRequestPostUsesCreateDeadline(t *testing.T) {
	input := basicCSR()
	input.CreateTimeout = new("175ms")
	received := make(chan csrCall, 1)
	c := csrServer(t, func(w http.ResponseWriter, req *http.Request) {
		body, err := io.ReadAll(req.Body)
		if !assert.NoError(t, err) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		received <- csrCall{req.Method, req.URL.Path, body}
		select {
		case <-req.Context().Done():
		case <-time.After(time.Second):
		}
	})
	out, err := input.Create(t.Context(), c)
	require.Nil(t, out)
	require.True(t, errors.Is(err, context.DeadlineExceeded), "%v", err)
	select {
	case call := <-received:
		require.Equal(t, http.MethodPost, call.Method)
		require.Equal(t, csrPath, call.Path)
		require.JSONEq(t, string(csrJSON(t, expectedCSR())), string(call.Body))
	default:
		t.Fatal("create did not submit the CSR before the deadline")
	}
}

func TestCertificateSigningRequestConfigurationReplacement(t *testing.T) {
	def := (&svc.CertificateSigningRequestResource{}).ResourceDefinition()
	require.Len(t, def.Replace.ConfigurationFields, 3)
}
