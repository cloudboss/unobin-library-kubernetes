package v1

import (
	"testing"

	"github.com/cloudboss/unobin/pkg/encoding/ub"
	"github.com/stretchr/testify/require"
)

func TestPersistentVolumeClaimNativeConstraints(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*PersistentVolumeClaimResource)
		valid  bool
	}{
		{"generated", func(*PersistentVolumeClaimResource) {}, true},
		{"named", func(r *PersistentVolumeClaimResource) {
			r.Object.Metadata = ConfigMapMetadata{
				Name: new("dotted.name")}
		}, true},
		{"missing", func(r *PersistentVolumeClaimResource) {
			r.Object.Metadata = ConfigMapMetadata{}
		}, false},
		{"empty", func(r *PersistentVolumeClaimResource) {
			r.Object.Metadata.GenerateName = new("")
		}, false},
		{"both", func(r *PersistentVolumeClaimResource) { r.Object.Metadata.Name = new("name") }, false},
		{"bad name", func(r *PersistentVolumeClaimResource) {
			r.Object.Metadata = ConfigMapMetadata{
				Name: new("UPPER")}
		}, false},
		{"bad mode", func(r *PersistentVolumeClaimResource) {
			r.Object.Spec.VolumeMode = new("filesystem")
		}, false},
		{"empty mode", func(r *PersistentVolumeClaimResource) {
			r.Object.Spec.VolumeMode = new("")
		}, false},
		{"bad access", func(r *PersistentVolumeClaimResource) {
			r.Object.Spec.AccessModes = []string{"bad"}
		}, false},
		{"empty access", func(r *PersistentVolumeClaimResource) {
			r.Object.Spec.AccessModes = []string{}
		}, true},
		{"bad label", func(r *PersistentVolumeClaimResource) {
			r.Object.Metadata.Labels = &map[string]string{
				"bad key": "value"}
		}, false},
		{"bad annotation", func(r *PersistentVolumeClaimResource) {
			r.Object.Metadata.Annotations =
				&map[string]string{"bad key": "value"}
		}, false},
		{"bad regex", func(r *PersistentVolumeClaimResource) { r.IgnoreLabels = &[]string{"["} }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := pvcInput()
			tc.change(r)
			diagnostics := checkNativeCoreInputs(t, "persistent-volume-claim", r)
			if tc.valid {
				require.Empty(t, diagnostics)
			} else {
				require.NotEmpty(t, diagnostics)
			}
		})
	}
}

func TestPersistentVolumeClaimReplacementDecisions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(*PersistentVolumeClaimResource)
		replace bool
	}{
		{"name", func(r *PersistentVolumeClaimResource) {
			r.Object.Metadata.Name = new("other")
			r.Object.Metadata.GenerateName = nil
		}, true},
		{"namespace", func(r *PersistentVolumeClaimResource) {
			r.Object.Metadata.Namespace = new("other")
		}, true},
		{"access", func(r *PersistentVolumeClaimResource) {
			r.Object.Spec.AccessModes = []string{"ReadOnlyMany"}
		},
			true},
		{"selector", func(r *PersistentVolumeClaimResource) {
			r.Object.Spec.Selector =
				&PersistentVolumeClaimSelector{}
		}, true},
		{"limits", func(r *PersistentVolumeClaimResource) {
			r.Object.Spec.Resources.Limits =
				&map[string]string{"storage": "1Gi"}
		}, true},
		{"volume", func(r *PersistentVolumeClaimResource) {
			r.Object.Spec.VolumeName = new("new")
		}, true},
		{"class", func(r *PersistentVolumeClaimResource) {
			r.Object.Spec.StorageClassName = new("new")
		}, true},
		{"mode", func(r *PersistentVolumeClaimResource) {
			r.Object.Spec.VolumeMode = new("Block")
		}, true},
		{"decrease", func(r *PersistentVolumeClaimResource) {
			r.Object.Spec.Resources.Requests =
				&map[string]string{"storage": "512Mi"}
		}, true},
		{"increase", func(r *PersistentVolumeClaimResource) {
			r.Object.Spec.Resources.Requests =
				&map[string]string{"storage": "2Gi"}
		}, false},
		{"equivalent", func(r *PersistentVolumeClaimResource) {
			r.Object.Spec.Resources.Requests =
				&map[string]string{"storage": "1024Mi"}
		}, false},
		{"nonstorage", func(r *PersistentVolumeClaimResource) {
			r.Object.Spec.Resources.Requests =
				&map[string]string{"storage": "1Gi", "cpu": "1"}
		}, false},
		{"wait", func(r *PersistentVolumeClaimResource) { r.WaitUntilBound = new(true) }, false},
		{"timeout", func(r *PersistentVolumeClaimResource) { r.CreateTimeout = new("1s") }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := pvcInput()
			tc.change(r)
			p := persistentVolumeClaimPrior{Inputs: *pvcInput(), Outputs: savedPVC("server")}
			replace, err := pvcReplacement(r, p)
			require.NoError(t, err)
			if tc.replace {
				require.True(t, replace)
			} else {
				require.False(t, replace)
			}
		})
	}
	before := pvcInput()
	after := pvcInput()
	before.Object.Spec.Resources.Limits = &map[string]string{"storage": "1Gi"}
	after.Object.Spec.Resources.Limits = &map[string]string{"storage": "1024Mi"}
	require.True(t, pvcObjectsEqual(before.Object, after.Object))
	before.Object.Spec.Selector = &PersistentVolumeClaimSelector{
		MatchExpressions: &[]PersistentVolumeClaimExpression{{Values: &[]string{"b", "a", "b"}}},
	}
	after.Object.Spec.Selector = &PersistentVolumeClaimSelector{
		MatchExpressions: &[]PersistentVolumeClaimExpression{{
			Key: new(""), Operator: new(""), Values: &[]string{"a", "b"},
		}},
	}
	require.True(t, pvcObjectsEqual(before.Object, after.Object))
	after.Object.Spec.Selector = nil
	replace, err := pvcReplacement(after, persistentVolumeClaimPrior{Inputs: *before})
	require.NoError(t, err)
	require.True(t, replace)
}

func TestPersistentVolumeClaimEffectiveDefaults(t *testing.T) {
	before := pvcInput()
	before.WaitUntilBound = nil
	body, err := ub.Marshal(before)
	require.NoError(t, err)
	encoded := map[string]any{}
	require.NoError(t, ub.Unmarshal(body, &encoded))
	after := pvcInput()
	after.WaitUntilBound = new(true)
	after.CreateTimeout = new("300s")
	after.IgnoreAnnotations = &[]string{}
	after.IgnoreLabels = &[]string{}
	after.Object.Spec.Resources.Requests = &map[string]string{"storage": "1024Mi"}
	after.Object.Spec.Resources.Limits = &map[string]string{}
	after.Object.Spec.AccessModes = []string{"ReadWriteOnce", "ReadWriteOnce"}
	equal, err := pvcResourceRegistration().InputsEqual(after, encoded)
	require.NoError(t, err)
	require.True(t, equal)
}
