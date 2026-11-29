package v1

import (
	"testing"

	"github.com/cloudboss/unobin/pkg/encoding/ub"
	"github.com/stretchr/testify/require"

	"github.com/cloudboss/unobin-library-kubernetes/internal/testutil"
)

func checkNativeJobInputs(t *testing.T, input any) []string {
	t.Helper()
	schema := testutil.ReadLibrarySchema(t, "../../../../api/batch/v1")
	encoded, err := ub.Marshal(input)
	require.NoError(t, err)
	var values map[string]any
	require.NoError(t, ub.Unmarshal(encoded, &values))
	return testutil.CheckConstraints(t, schema.Resources["job"], values)
}

func TestNativeJobInputs(t *testing.T) {
	require.Empty(t, checkNativeJobInputs(t, job()))
	require.Empty(t, checkNativeJobInputs(t, fullInput(t)))
	for _, test := range []struct {
		name string
		set  func(*JobResource)
	}{
		{"missing identity", func(r *JobResource) { r.Metadata.Name = nil }},
		{"both identities", func(r *JobResource) { r.Metadata.GenerateName = new("prefix-") }},
		{"empty name", func(r *JobResource) { r.Metadata.Name = new("") }},
		{"invalid name", func(r *JobResource) { r.Metadata.Name = new("BAD") }},
		{"label", func(r *JobResource) {
			r.Metadata.Labels = new(map[string]string{"bad key": "value"})
		}},
		{"completion mode", func(r *JobResource) { r.Spec.CompletionMode = new("bad") }},
		{"parallelism", func(r *JobResource) { r.Spec.Parallelism = new(int64(-1)) }},
		{"deadline", func(r *JobResource) { r.Spec.ActiveDeadlineSeconds = new(int64(0)) }},
		{"timeout", func(r *JobResource) { r.CreateTimeout = new("0s") }},
		{"regex", func(r *JobResource) { r.IgnoreLabels = new([]string{"["}) }},
		{"exit zero", func(r *JobResource) {
			r.Spec.PodFailurePolicy = &PodFailurePolicy{Rule: []PodFailureRule{{
				OnExitCodes: &ExitCodes{Values: []int64{0}},
			}}}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := job()
			test.set(r)
			require.NotEmpty(t, checkNativeJobInputs(t, r))
		})
	}
	for _, policy := range []string{"Always", "OnFailure", "Never"} {
		r := job()
		r.Spec.Template.Spec.RestartPolicy = &policy
		require.Empty(t, checkNativeJobInputs(t, r))
	}
	r := job()
	r.Metadata.Name, r.Metadata.GenerateName = nil, new("generated-")
	r.Spec.Template.Spec = nil
	require.Empty(t, checkNativeJobInputs(t, r))
}
