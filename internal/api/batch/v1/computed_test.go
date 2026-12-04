package v1

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/cloudboss/unobin/pkg/encoding/ub"
	"github.com/cloudboss/unobin/pkg/runtime"
	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	config "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
)

type computedCase struct {
	name    string
	set     func(*JobResource, bool)
	omit    func(*JobResource)
	observe func(*batchv1.Job, bool)
}

func computedCases() []computedCase {
	return []computedCase{
		{
			name: "name",
			set: func(r *JobResource, other bool) {
				name := "example"
				if other {
					name = "other"
				}
				r.Metadata.Name = &name
			},
			omit: func(r *JobResource) { r.Metadata.Name = nil },
			observe: func(obj *batchv1.Job, other bool) {
				obj.Name = "example"
				if other {
					obj.Name = "other"
				}
			},
		},
		{
			name: "completion mode",
			set: func(r *JobResource, other bool) {
				mode := "NonIndexed"
				if other {
					mode = "Indexed"
				}
				r.Spec.CompletionMode = &mode
			},
			omit: func(r *JobResource) { r.Spec.CompletionMode = nil },
			observe: func(obj *batchv1.Job, other bool) {
				mode := batchv1.NonIndexedCompletion
				if other {
					mode = batchv1.IndexedCompletion
				}
				obj.Spec.CompletionMode = &mode
			},
		},
		{
			name: "selector",
			set: func(r *JobResource, other bool) {
				value := "app"
				if other {
					value = "other"
				}
				r.Spec.Selector = &Selector{MatchLabels: new(map[string]string{"app": value})}
			},
			omit: func(r *JobResource) { r.Spec.Selector = nil },
			observe: func(obj *batchv1.Job, other bool) {
				value := "app"
				if other {
					value = "other"
				}
				obj.Spec.Selector = &metav1.LabelSelector{MatchLabels: map[string]string{"app": value}}
			},
		},
		{
			name: "template name",
			set: func(r *JobResource, other bool) {
				value := "pod"
				if other {
					value = "other"
				}
				r.Spec.Template.Metadata.Name = &value
			},
			omit: func(r *JobResource) { r.Spec.Template.Metadata.Name = nil },
			observe: func(obj *batchv1.Job, other bool) {
				obj.Spec.Template.Name = "pod"
				if other {
					obj.Spec.Template.Name = "other"
				}
			},
		},
		{
			name: "image pull policy",
			set: func(r *JobResource, other bool) {
				value := "IfNotPresent"
				if other {
					value = "Always"
				}
				(*r.Spec.Template.Spec.Container)[0].ImagePullPolicy = &value
			},
			omit: func(r *JobResource) { (*r.Spec.Template.Spec.Container)[0].ImagePullPolicy = nil },
			observe: func(obj *batchv1.Job, other bool) {
				obj.Spec.Template.Spec.Containers[0].ImagePullPolicy = corev1.PullIfNotPresent
				if other {
					obj.Spec.Template.Spec.Containers[0].ImagePullPolicy = corev1.PullAlways
				}
			},
		},
		{
			name: "resources",
			set: func(r *JobResource, other bool) {
				value := "100m"
				if other {
					value = "200m"
				}
				(*r.Spec.Template.Spec.Container)[0].Resources = &Resources{
					Requests: new(map[string]string{"cpu": value}),
				}
			},
			omit: func(r *JobResource) { (*r.Spec.Template.Spec.Container)[0].Resources = nil },
			observe: func(obj *batchv1.Job, other bool) {
				value := "100m"
				if other {
					value = "200m"
				}
				obj.Spec.Template.Spec.Containers[0].Resources.Requests = corev1.ResourceList{
					corev1.ResourceCPU: resource.MustParse(value),
				}
			},
		},
		{
			name: "readiness gates",
			set: func(r *JobResource, other bool) {
				value := "example.com/ready"
				if other {
					value = "example.com/other"
				}
				r.Spec.Template.Spec.ReadinessGate = new([]ReadinessGate{{ConditionType: value}})
			},
			omit: func(r *JobResource) { r.Spec.Template.Spec.ReadinessGate = nil },
			observe: func(obj *batchv1.Job, other bool) {
				value := "example.com/ready"
				if other {
					value = "example.com/other"
				}
				obj.Spec.Template.Spec.ReadinessGates = []corev1.PodReadinessGate{{
					ConditionType: corev1.PodConditionType(value),
				}}
			},
		},
	}
}

func TestComputedUpdateBaseline(t *testing.T) {
	for _, tc := range computedCases() {
		for _, latest := range []bool{false, true} {
			name := "saved"
			if latest {
				name = "observed"
			}
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				input := job()
				input.WaitForCompletion = new(false)
				tc.omit(input)
				obj, err := input.expand(nil)
				require.NoError(t, err)
				obj.UID = "uid"
				tc.observe(obj, false)
				saved, err := input.output(obj, "server")
				require.NoError(t, err)
				tc.observe(obj, latest)
				var methods []string
				c := testAPI(t, func(w http.ResponseWriter, req *http.Request) {
					methods = append(methods, req.Method)
					if req.Method == "PATCH" {
						patchJob(t, req, obj)
					}
					require.NoError(t, json.NewEncoder(w).Encode(obj))
				})
				saved.Server = *c.Server
				p := prior{Inputs: *input, Outputs: saved}
				if latest {
					p.Observed, err = input.output(obj, *c.Server)
					require.NoError(t, err)
				}
				before, err := ub.Marshal(input)
				require.NoError(t, err)
				desired := job()
				desired.WaitForCompletion = new(false)
				tc.set(desired, latest)
				out, err := desired.Update(t.Context(), c, p)
				require.NoError(t, err)
				require.Equal(t, "uid", out.UID)
				require.Equal(t, []string{"GET", "PATCH"}, methods)
				after, err := ub.Marshal(input)
				require.NoError(t, err)
				require.Equal(t, before, after)
				methods = nil
				tc.set(desired, !latest)
				_, err = desired.Update(t.Context(), c, p)
				require.ErrorContains(t, err, "replacement")
				require.NotContains(t, methods, "PATCH")
			})
		}
	}
}

func testJobRegistration(t *testing.T) runtime.ResourceRegistration {
	base := runtime.MakeResource[JobResource, *JobResourceOutput, *config.Configuration](
		(&JobResource{}).ResourceDefinition())
	registered := MakeJobRegistration[JobResource, *JobResourceOutput](
		base, base.Read, base.KnownReplacementReasons)
	var checked runtime.ResourceRegistration = checkReplacementMethods(
		t, registered, registered.ReplacementReasons, registered.KnownReplacementReasons)
	return checked
}
