package v1

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/cloudboss/unobin/pkg/encoding/ub"
	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type cronJobComputedCase struct {
	name    string
	set     func(*CronJobResource, bool)
	omit    func(*CronJobResource)
	observe func(*batchv1.CronJob, bool)
}

func cronJobComputedCases() []cronJobComputedCase {
	return []cronJobComputedCase{
		{
			name: "job template name",
			set: func(r *CronJobResource, other bool) {
				name := "example"
				if other {
					name = "other"
				}
				r.Spec.JobTemplate.Metadata.Name = &name
			},
			omit: func(r *CronJobResource) { r.Spec.JobTemplate.Metadata.Name = nil },
			observe: func(obj *batchv1.CronJob, other bool) {
				obj.Spec.JobTemplate.Name = "example"
				if other {
					obj.Spec.JobTemplate.Name = "other"
				}
			},
		},
		{
			name: "completion mode",
			set: func(r *CronJobResource, other bool) {
				mode := "NonIndexed"
				if other {
					mode = "Indexed"
				}
				r.Spec.JobTemplate.Spec.CompletionMode = &mode
			},
			omit: func(r *CronJobResource) { r.Spec.JobTemplate.Spec.CompletionMode = nil },
			observe: func(obj *batchv1.CronJob, other bool) {
				mode := batchv1.NonIndexedCompletion
				if other {
					mode = batchv1.IndexedCompletion
				}
				obj.Spec.JobTemplate.Spec.CompletionMode = &mode
			},
		},
		{
			name: "selector",
			set: func(r *CronJobResource, other bool) {
				value := "app"
				if other {
					value = "other"
				}
				r.Spec.JobTemplate.Spec.Selector = &Selector{MatchLabels: new(map[string]string{"app": value})}
			},
			omit: func(r *CronJobResource) { r.Spec.JobTemplate.Spec.Selector = nil },
			observe: func(obj *batchv1.CronJob, other bool) {
				value := "app"
				if other {
					value = "other"
				}
				obj.Spec.JobTemplate.Spec.Selector = &metav1.LabelSelector{
					MatchLabels: map[string]string{"app": value},
				}
			},
		},
		{
			name: "template name",
			set: func(r *CronJobResource, other bool) {
				value := "pod"
				if other {
					value = "other"
				}
				r.Spec.JobTemplate.Spec.Template.Metadata.Name = &value
			},
			omit: func(r *CronJobResource) { r.Spec.JobTemplate.Spec.Template.Metadata.Name = nil },
			observe: func(obj *batchv1.CronJob, other bool) {
				obj.Spec.JobTemplate.Spec.Template.Name = "pod"
				if other {
					obj.Spec.JobTemplate.Spec.Template.Name = "other"
				}
			},
		},
		{
			name: "image pull policy",
			set: func(r *CronJobResource, other bool) {
				value := "IfNotPresent"
				if other {
					value = "Always"
				}
				(*r.Spec.JobTemplate.Spec.Template.Spec.Container)[0].ImagePullPolicy = &value
			},
			omit: func(r *CronJobResource) {
				(*r.Spec.JobTemplate.Spec.Template.Spec.Container)[0].ImagePullPolicy = nil
			},
			observe: func(obj *batchv1.CronJob, other bool) {
				obj.Spec.JobTemplate.Spec.Template.Spec.Containers[0].ImagePullPolicy = corev1.PullIfNotPresent
				if other {
					obj.Spec.JobTemplate.Spec.Template.Spec.Containers[0].ImagePullPolicy = corev1.PullAlways
				}
			},
		},
		{
			name: "resources",
			set: func(r *CronJobResource, other bool) {
				value := "100m"
				if other {
					value = "200m"
				}
				(*r.Spec.JobTemplate.Spec.Template.Spec.Container)[0].Resources = &Resources{
					Requests: new(map[string]string{"cpu": value}),
				}
			},
			omit: func(r *CronJobResource) {
				(*r.Spec.JobTemplate.Spec.Template.Spec.Container)[0].Resources = nil
			},
			observe: func(obj *batchv1.CronJob, other bool) {
				value := "100m"
				if other {
					value = "200m"
				}
				obj.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Resources.Requests = corev1.ResourceList{
					corev1.ResourceCPU: resource.MustParse(value),
				}
			},
		},
		{
			name: "readiness gates",
			set: func(r *CronJobResource, other bool) {
				value := "example.com/ready"
				if other {
					value = "example.com/other"
				}
				r.Spec.JobTemplate.Spec.Template.Spec.ReadinessGate =
					new([]ReadinessGate{{ConditionType: value}})
			},
			omit: func(r *CronJobResource) { r.Spec.JobTemplate.Spec.Template.Spec.ReadinessGate = nil },
			observe: func(obj *batchv1.CronJob, other bool) {
				value := "example.com/ready"
				if other {
					value = "example.com/other"
				}
				obj.Spec.JobTemplate.Spec.Template.Spec.ReadinessGates = []corev1.PodReadinessGate{{
					ConditionType: corev1.PodConditionType(value),
				}}
			},
		},
	}
}

func TestCronJobComputedUpdateBaseline(t *testing.T) {
	for _, tc := range cronJobComputedCases() {
		for _, latest := range []bool{false, true} {
			name := "saved"
			if latest {
				name = "observed"
			}
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				input := cronJob()
				tc.omit(input)
				obj, err := input.prepare(nil)
				require.NoError(t, err)
				obj.UID = "uid"
				tc.observe(obj, false)
				saved, err := input.output(obj, "server", input.Metadata)
				require.NoError(t, err)
				tc.observe(obj, latest)
				var methods []string
				c := cronJobAPI(t, func(w http.ResponseWriter, req *http.Request) {
					methods = append(methods, req.Method)
					if req.Method == "PUT" {
						require.NoError(t, json.NewDecoder(req.Body).Decode(obj))
					}
					require.NoError(t, json.NewEncoder(w).Encode(obj))
				})
				saved.Server = *c.Server
				p := cronJobPrior{Inputs: *input, Outputs: saved}
				if latest {
					p.Observed, err = input.output(obj, *c.Server, input.Metadata)
					require.NoError(t, err)
				}
				before, err := ub.Marshal(input)
				require.NoError(t, err)
				desired := cronJob()
				tc.set(desired, latest)
				out, err := desired.Update(t.Context(), c, p)
				require.NoError(t, err)
				require.Equal(t, "uid", out.UID)
				require.Equal(t, []string{"GET", "PUT", "GET"}, methods)
				after, err := ub.Marshal(input)
				require.NoError(t, err)
				require.Equal(t, before, after)
				methods = nil
				tc.set(desired, !latest)
				_, err = desired.Update(t.Context(), c, p)
				require.ErrorContains(t, err, "replacement")
				require.NotContains(t, methods, "PUT")
			})
		}
	}
}
