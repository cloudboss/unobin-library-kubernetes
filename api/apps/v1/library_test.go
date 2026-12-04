package v1

import (
	"testing"

	"github.com/cloudboss/unobin/pkg/sdk/cfg"
	"github.com/stretchr/testify/require"

	config "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	"github.com/cloudboss/unobin-library-kubernetes/internal/testutil"
)

func TestLibrarySchema(t *testing.T) {
	schema := testutil.ReadLibrarySchema(t, ".")
	view, err := cfg.View(config.LibraryConfiguration())
	require.NoError(t, err)
	require.Equal(t, view.SchemaDigest, schema.ConfigurationDigest)
}
