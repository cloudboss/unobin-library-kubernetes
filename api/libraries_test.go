package api_test

import (
	"testing"

	"github.com/cloudboss/unobin/pkg/runtime"
	"github.com/cloudboss/unobin/pkg/sdk/cfg"
	"github.com/stretchr/testify/require"

	admissionregistration "github.com/cloudboss/unobin-library-kubernetes/api/admissionregistration/v1"
	apiextensions "github.com/cloudboss/unobin-library-kubernetes/api/apiextensions/v1"
	apiregistration "github.com/cloudboss/unobin-library-kubernetes/api/apiregistration/v1"
	apps "github.com/cloudboss/unobin-library-kubernetes/api/apps/v1"
	authentication "github.com/cloudboss/unobin-library-kubernetes/api/authentication/v1"
	authorization "github.com/cloudboss/unobin-library-kubernetes/api/authorization/v1"
	autoscalingv1 "github.com/cloudboss/unobin-library-kubernetes/api/autoscaling/v1"
	autoscaling "github.com/cloudboss/unobin-library-kubernetes/api/autoscaling/v2"
	batch "github.com/cloudboss/unobin-library-kubernetes/api/batch/v1"
	certificates "github.com/cloudboss/unobin-library-kubernetes/api/certificates/v1"
	coordination "github.com/cloudboss/unobin-library-kubernetes/api/coordination/v1"
	core "github.com/cloudboss/unobin-library-kubernetes/api/core/v1"
	discovery "github.com/cloudboss/unobin-library-kubernetes/api/discovery/v1"
	networking "github.com/cloudboss/unobin-library-kubernetes/api/networking/v1"
	node "github.com/cloudboss/unobin-library-kubernetes/api/node/v1"
	policy "github.com/cloudboss/unobin-library-kubernetes/api/policy/v1"
	rbac "github.com/cloudboss/unobin-library-kubernetes/api/rbac/v1"
	scheduling "github.com/cloudboss/unobin-library-kubernetes/api/scheduling/v1"
	storage "github.com/cloudboss/unobin-library-kubernetes/api/storage/v1"
	config "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	"github.com/cloudboss/unobin-library-kubernetes/internal/testutil"
)

func TestLibraryConfiguration(t *testing.T) {
	view, err := cfg.View(config.LibraryConfiguration())
	require.NoError(t, err)
	for _, entry := range []struct {
		path string
		new  func() *runtime.Library
	}{
		{path: "core/v1", new: core.Library},
		{path: "coordination/v1", new: coordination.Library},
		{path: "apps/v1", new: apps.Library},
		{path: "batch/v1", new: batch.Library},
		{path: "networking/v1", new: networking.Library},
		{path: "rbac/v1", new: rbac.Library},
		{path: "storage/v1", new: storage.Library},
		{path: "autoscaling/v1", new: autoscalingv1.Library},
		{path: "autoscaling/v2", new: autoscaling.Library},
		{path: "policy/v1", new: policy.Library},
		{path: "apiextensions/v1", new: apiextensions.Library},
		{path: "apiregistration/v1", new: apiregistration.Library},
		{path: "admissionregistration/v1", new: admissionregistration.Library},
		{path: "authentication/v1", new: authentication.Library},
		{path: "authorization/v1", new: authorization.Library},
		{path: "certificates/v1", new: certificates.Library},
		{path: "discovery/v1", new: discovery.Library},
		{path: "node/v1", new: node.Library},
		{path: "scheduling/v1", new: scheduling.Library},
	} {
		t.Run(entry.path, func(t *testing.T) {
			lib := entry.new()

			decoded, err := cfg.Decode(lib.Configuration, map[string]any{
				"server": "https://cluster.example", "token-file": "/run/token",
			})
			require.NoError(t, err)
			require.Equal(t, &config.Configuration{
				Server: new("https://cluster.example"), TokenFile: new("/run/token"),
			}, decoded)
			schema := testutil.ReadLibrarySchema(t, entry.path)
			require.Equal(t, view.Identity, schema.ConfigurationIdentity)
			require.Equal(t, view.SchemaDigest, schema.ConfigurationDigest)
		})
	}
}
