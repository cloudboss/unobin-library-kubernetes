package testutil

import (
	"path/filepath"
	"testing"

	"github.com/cloudboss/unobin/pkg/runtime"
	"github.com/stretchr/testify/require"
)

func TestReadLibrarySchema(t *testing.T) {
	apps := ReadLibrarySchema(t, "../../api/apps/v1")
	require.NotNil(t, apps.Resources["deployment"])
	require.True(t, apps.HasConfiguration)
	absolute, err := filepath.Abs("../../api/apps/v1")
	require.NoError(t, err)
	require.Same(t, apps, ReadLibrarySchema(t, absolute))
	require.Same(t, apps, ReadLibrarySchema(t, "../../api/apps/v1/../v1"))

	batch := ReadLibrarySchema(t, "../../api/batch/v1")
	require.NotSame(t, apps, batch)
	require.NotNil(t, batch.Resources["job"])
	require.NotContains(t, batch.Resources, "deployment")

	results := make(chan *runtime.LibrarySchema, 4)
	for range 4 {
		go func() {
			var schema *runtime.LibrarySchema
			defer func() { results <- schema }()
			schema = ReadLibrarySchema(t, "../../api/core/v1")
		}()
	}
	core := <-results
	require.NotNil(t, core.Resources["config-map"])
	for range 3 {
		require.Same(t, core, <-results)
	}
}
