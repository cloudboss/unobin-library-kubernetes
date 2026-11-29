package v1

import (
	"net/http"
	"testing"

	"github.com/cloudboss/unobin/pkg/encoding/ub"
	"github.com/cloudboss/unobin/pkg/runtime"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func podTestDiscovery(t *testing.T, w http.ResponseWriter, req *http.Request) bool {
	t.Helper()
	switch req.URL.Path {
	case "/api":
		respond(t, w, metav1.APIVersions{Versions: []string{"v1"}})
	case "/apis":
		respond(t, w, metav1.APIGroupList{})
	case "/api/v1":
		respond(t, w, metav1.APIResourceList{
			GroupVersion: "v1", APIResources: []metav1.APIResource{{
				Name: "pods", Kind: "Pod", Namespaced: true, Verbs: []string{"get", "delete"},
			}},
		})
	default:
		return false
	}
	return true
}

func podPlanInput(t *testing.T, value any) map[string]any {
	t.Helper()
	body, err := ub.Marshal(value)
	require.NoError(t, err)
	var inputs map[string]any
	require.NoError(t, ub.Unmarshal(body, &inputs))
	return inputs
}

func TestPodContainerReplacementPaths(t *testing.T) {
	baseline := fullPodInput(t).Spec
	encoded := podPlanInput(t, baseline)
	for _, test := range []struct {
		name    string
		change  func(*PodContainer)
		replace bool
	}{
		{"command", func(c *PodContainer) { c.Command = &[]string{"other"} }, true},
		{"args", func(c *PodContainer) { c.Args = &[]string{"other"} }, true},
		{"pull policy", func(c *PodContainer) { c.ImagePullPolicy = new("Always") }, true},
		{"working directory", func(c *PodContainer) { c.WorkingDir = new("/tmp") }, true},
		{"stdin", func(c *PodContainer) { c.Stdin = new(false) }, true},
		{"stdin once", func(c *PodContainer) { c.StdinOnce = new(false) }, true},
		{"tty", func(c *PodContainer) { c.TTY = new(false) }, true},
		{"restart omission", func(c *PodContainer) { c.RestartPolicy = nil }, false},
		{"message path", func(c *PodContainer) { c.TerminationMessagePath = new("/log") }, true},
		{"message policy", func(c *PodContainer) {
			c.TerminationMessagePolicy = new("FallbackToLogsOnError")
		}, true},
		{"env value", func(c *PodContainer) { (*c.Env)[0].Value = new("other") }, true},
		{"config key", func(c *PodContainer) {
			(*c.Env)[0].ValueFrom.ConfigMapKeyRef.Key = new("other")
		}, true},
		{"secret name", func(c *PodContainer) {
			(*c.Env)[0].ValueFrom.SecretKeyRef.Name = new("other")
		}, true},
		{"field path", func(c *PodContainer) {
			(*c.Env)[0].ValueFrom.FieldRef.FieldPath = new("metadata.namespace")
		}, true},
		{"env selector resource", func(c *PodContainer) {
			(*c.Env)[0].ValueFrom.ResourceFieldRef.Resource = "limits.cpu"
		}, true},
		{"env selector divisor", func(c *PodContainer) {
			(*c.Env)[0].ValueFrom.ResourceFieldRef.Divisor = new("1")
		}, false},
		{"env-from prefix", func(c *PodContainer) { (*c.EnvFrom)[0].Prefix = new("APP_") }, true},
		{"env-from config", func(c *PodContainer) {
			(*c.EnvFrom)[0].ConfigMapRef.Optional = new(false)
		}, true},
		{"env-from secret", func(c *PodContainer) {
			(*c.EnvFrom)[0].SecretRef.Name = "other"
		}, true},
		{"port", func(c *PodContainer) { (*c.Port)[0].ContainerPort = 80 }, true},
		{"host ip", func(c *PodContainer) { (*c.Port)[0].HostIP = new("192.0.2.1") }, true},
		{"post-start count", func(c *PodContainer) { c.Lifecycle.PostStart = nil }, true},
		{"pre-stop count", func(c *PodContainer) { c.Lifecycle.PreStop = nil }, true},
		{"hook leaf", func(c *PodContainer) {
			c.Lifecycle.PreStop.Exec.Command = &[]string{"other"}
		}, false},
		{"liveness count", func(c *PodContainer) { c.LivenessProbe = nil }, true},
		{"readiness count", func(c *PodContainer) { c.ReadinessProbe = nil }, true},
		{"startup count", func(c *PodContainer) { c.StartupProbe = nil }, true},
		{"probe leaf", func(c *PodContainer) {
			c.StartupProbe.FailureThreshold = new(int64(4))
		}, false},
		{"computed resources omitted", func(c *PodContainer) { c.Resources = nil }, false},
		{"limits omitted", func(c *PodContainer) { c.Resources.Limits = nil }, false},
		{"resource limits", func(c *PodContainer) {
			c.Resources.Limits = &map[string]string{"cpu": "1"}
		}, true},
		{"resource requests", func(c *PodContainer) {
			c.Resources.Requests = &map[string]string{"cpu": "1"}
		}, true},
		{"security context count", func(c *PodContainer) { c.SecurityContext = nil }, true},
		{"security privilege", func(c *PodContainer) {
			c.SecurityContext.AllowPrivilegeEscalation = new(false)
		}, true},
		{"security capabilities", func(c *PodContainer) {
			c.SecurityContext.Capabilities.Drop = &[]string{"ALL"}
		}, true},
		{"selinux", func(c *PodContainer) { c.SecurityContext.SELinuxOptions.Role = new("other") },
			true},
		{"seccomp", func(c *PodContainer) {
			c.SecurityContext.SeccompProfile.LocalhostProfile = new("other-profile")
		}, true},
		{"mount count", func(c *PodContainer) { c.VolumeMount = nil }, true},
		{"mount leaf", func(c *PodContainer) { (*c.VolumeMount)[0].MountPath = "/other" }, false},
		{"device count", func(c *PodContainer) { c.VolumeDevice = nil }, true},
		{"device leaf", func(c *PodContainer) { (*c.VolumeDevice)[0].DevicePath = "/dev/other" },
			false},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, initContainer := range []bool{false, true} {
				var after PodSpec
				require.NoError(t, runtime.Decode(&after, encoded))
				containers := after.Container
				if initContainer {
					containers = after.InitContainer
				}
				test.change(&(*containers)[0])
				require.Equal(t, test.replace, podSpecChanged(baseline, after, true),
					"init container: %t", initContainer)
			}
		})
	}
}
