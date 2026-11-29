package v1

import (
	"strings"
	"testing"

	"github.com/cloudboss/unobin/pkg/encoding/ub"
	"github.com/stretchr/testify/require"

	"github.com/cloudboss/unobin-library-kubernetes/internal/testutil"
)

func checkNativeCronJobInputs(t *testing.T, input any) []string {
	t.Helper()
	schema := testutil.ReadLibrarySchema(t, "../../../../api/batch/v1")
	encoded, err := ub.Marshal(input)
	require.NoError(t, err)
	var values map[string]any
	require.NoError(t, ub.Unmarshal(encoded, &values))
	return testutil.CheckConstraints(t, schema.Resources["cron-job"], values)
}

func TestNativeCronJobInputs(t *testing.T) {
	require.Empty(t, checkNativeCronJobInputs(t, cronJob()))
	require.Empty(t, checkNativeCronJobInputs(t, cronJobFullInput(t)))
	for _, test := range []struct {
		name string
		set  func(*CronJobResource)
	}{
		{"missing identity", func(r *CronJobResource) { r.Metadata.Name = nil }},
		{"both identities", func(r *CronJobResource) { r.Metadata.GenerateName = new("prefix-") }},
		{"empty name", func(r *CronJobResource) { r.Metadata.Name = new("") }},
		{"invalid name", func(r *CronJobResource) { r.Metadata.Name = new("BAD") }},
		{"label", func(r *CronJobResource) {
			r.Metadata.Labels = new(map[string]string{"bad key": "value"})
		}},
		{"completion mode", func(r *CronJobResource) {
			r.Spec.JobTemplate.Spec.CompletionMode = new("bad")
		}},
		{"parallelism", func(r *CronJobResource) {
			r.Spec.JobTemplate.Spec.Parallelism = new(int64(-1))
		}},
		{"deadline", func(r *CronJobResource) {
			r.Spec.JobTemplate.Spec.ActiveDeadlineSeconds = new(int64(0))
		}},
		{"timeout", func(r *CronJobResource) { r.DeleteTimeout = new("0s") }},
		{"regex", func(r *CronJobResource) { r.IgnoreLabels = new([]string{"["}) }},
		{"exit zero", func(r *CronJobResource) {
			r.Spec.JobTemplate.Spec.PodFailurePolicy = &PodFailurePolicy{Rule: []PodFailureRule{{
				OnExitCodes: &ExitCodes{Values: []int64{0}},
			}}}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := cronJob()
			test.set(r)
			require.NotEmpty(t, checkNativeCronJobInputs(t, r))
		})
	}
	for _, policy := range []string{"Always", "OnFailure", "Never"} {
		r := cronJob()
		r.Spec.JobTemplate.Spec.Template.Spec.RestartPolicy = &policy
		require.Empty(t, checkNativeCronJobInputs(t, r))
	}
	r := cronJob()
	r.Metadata.Name, r.Metadata.GenerateName = nil, new("generated-")
	r.Spec.JobTemplate.Spec.Template.Spec = nil
	require.Empty(t, checkNativeCronJobInputs(t, r))
}

func TestCronJobMetadataRules(t *testing.T) {
	for _, level := range []string{"outer", "job", "pod"} {
		for _, test := range []struct {
			name  string
			edit  func(*CronJobMetadata)
			valid bool
		}{
			{"label empty", func(m *CronJobMetadata) { m.Labels = new(map[string]string{"key": ""}) }, true},
			{"qualified", func(m *CronJobMetadata) {
				m.Labels = new(map[string]string{"example.com/Key_1": "Value.1"})
			}, true},
			{"label length", func(m *CronJobMetadata) {
				m.Labels = new(map[string]string{"key": strings.Repeat("a", 64)})
			}, false},
			{"key length", func(m *CronJobMetadata) {
				m.Labels = new(map[string]string{strings.Repeat("a", 64): "v"})
			}, false},
			{"prefix case", func(m *CronJobMetadata) {
				m.Labels = new(map[string]string{"Example.com/key": "v"})
			}, false},
			{"annotation case", func(m *CronJobMetadata) {
				m.Annotations = new(map[string]string{"EXAMPLE.COM/Key": "v"})
			}, true},
			{"invalid name", func(m *CronJobMetadata) { m.Name = new("BAD") }, false},
			{"long name", func(m *CronJobMetadata) { m.Name = new(strings.Repeat("a", 254)) }, false},
			{"prefix", func(m *CronJobMetadata) { m.Name = nil; m.GenerateName = new("test-") }, true},
		} {
			t.Run(level+"/"+test.name, func(t *testing.T) {
				r := cronJob()
				target := &r.Metadata
				if level == "job" {
					target = &r.Spec.JobTemplate.Metadata
				}
				if level == "pod" {
					temp := CronJobMetadata(r.Spec.JobTemplate.Metadata)
					test.edit(&temp)
					r.Spec.JobTemplate.Spec.Template.Metadata = TemplateMetadata{
						Name: temp.Name, GenerateName: temp.GenerateName,
						Labels: temp.Labels, Annotations: temp.Annotations,
					}
				} else {
					test.edit(target)
				}
				messages := checkNativeCronJobInputs(t, r)
				if test.valid {
					require.Empty(t, messages)
				} else {
					require.NotEmpty(t, messages)
				}
			})
		}
	}
}

func TestCronJobEmbeddedIdentityRules(t *testing.T) {
	for _, level := range []string{"job", "pod"} {
		for _, state := range []string{"empty", "name", "prefix", "both"} {
			t.Run(level+"/"+state, func(t *testing.T) {
				r := cronJob()
				name, prefix := (*string)(nil), (*string)(nil)
				if state == "name" || state == "both" {
					name = new("template-name")
				}
				if state == "prefix" || state == "both" {
					prefix = new("template-prefix-")
				}
				if level == "job" {
					r.Spec.JobTemplate.Metadata.Name, r.Spec.JobTemplate.Metadata.GenerateName = name, prefix
				} else {
					metadata := &r.Spec.JobTemplate.Spec.Template.Metadata
					metadata.Name, metadata.GenerateName = name, prefix
				}
				diagnostics := checkNativeCronJobInputs(t, r)
				if state == "both" {
					require.NotEmpty(t, diagnostics)
					require.Contains(t, strings.Join(diagnostics, "\n"), "at-most-one-of")
					return
				}
				require.Empty(t, diagnostics)
				obj, err := r.prepare(nil)
				require.NoError(t, err)
				actualName, actualPrefix := obj.Spec.JobTemplate.Name, obj.Spec.JobTemplate.GenerateName
				if level == "pod" {
					actualName = obj.Spec.JobTemplate.Spec.Template.Name
					actualPrefix = obj.Spec.JobTemplate.Spec.Template.GenerateName
				}
				require.Equal(t, textDefault(name, ""), actualName)
				require.Equal(t, textDefault(prefix, ""), actualPrefix)
				baseline, err := r.output(obj, "server", r.Metadata)
				require.NoError(t, err)
				prior := cronJobPrior{Inputs: *r, Outputs: baseline}
				desired := *r
				if level == "job" {
					desired.Spec.JobTemplate.Metadata.Name = nil
					desired.Spec.JobTemplate.Metadata.GenerateName = new("changed-prefix-")
				} else {
					metadata := &desired.Spec.JobTemplate.Spec.Template.Metadata
					metadata.Name, metadata.GenerateName = nil, new("changed-prefix-")
				}
				require.Empty(t, checkNativeCronJobInputs(t, &desired))
				_, changed := desired.immutableChanges(prior)
				require.True(t, changed)
			})
		}
	}
}
