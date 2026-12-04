package helm

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPreparePostRenderer(t *testing.T) {
	renderer, err := PreparePostRenderer("testdata/postrender/arguments", []string{"first", "second"})
	require.NoError(t, err)
	got, err := renderer.Run(bytes.NewBufferString("manifest\n"))
	require.NoError(t, err)
	require.Equal(t, "first\nsecond\nmanifest\n", got.String())
	path, err := filepath.Abs("testdata/postrender")
	require.NoError(t, err)
	t.Setenv("PATH", path+":/usr/bin:/bin")
	_, err = PreparePostRenderer("arguments", nil)
	require.NoError(t, err)
	_, err = PreparePostRenderer("missing-private-path", nil)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "missing-private-path")
	renderer, err = PreparePostRenderer("testdata/postrender/failure", nil)
	require.NoError(t, err)
	got, err = renderer.Run(bytes.NewBufferString("private-manifest"))
	require.Error(t, err)
	require.Nil(t, got)
	require.NotContains(t, err.Error(), "private-stderr")
	require.NotContains(t, err.Error(), "private-manifest")
}
