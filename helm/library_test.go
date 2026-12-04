package helm

import (
	"testing"

	"github.com/cloudboss/unobin/pkg/libraryapi"
	"github.com/cloudboss/unobin/pkg/sdk/cfg"
	"github.com/stretchr/testify/require"

	config "github.com/cloudboss/unobin-library-kubernetes/config/helm"
	"github.com/cloudboss/unobin-library-kubernetes/internal/testutil"
)

func TestLibrary(t *testing.T) {
	lib := Library()
	require.Equal(t, "helm", lib.Name)
	require.Empty(t, lib.Resources)
	require.Empty(t, lib.DataSources)
	require.Empty(t, lib.Actions)
	require.NoError(t, libraryapi.Check(lib.Compatibility.RequiredAPI, libraryapi.Current()))
	view, err := cfg.View(config.LibraryConfiguration())
	require.NoError(t, err)
	schema := testutil.ReadLibrarySchema(t, ".")
	require.Equal(t, view.Identity, schema.ConfigurationIdentity)
	require.Equal(t, view.SchemaDigest, schema.ConfigurationDigest)
	require.Equal(t, view.NonpersistentPaths, schema.ConfigurationNonpersistentPaths)
	require.Empty(t, schema.Resources)
	require.Empty(t, schema.DataSources)
	require.Empty(t, schema.Actions)
}
