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
	_, err = PreparePostRenderer("missing-tool", nil)
	require.ErrorContains(t, err, "prepare Helm postrenderer:")
	require.ErrorContains(t, err, "executable file not found")
	renderer, err = PreparePostRenderer("testdata/postrender/failure", nil)
	require.NoError(t, err)
	got, err = renderer.Run(bytes.NewBufferString("private-manifest"))
	require.ErrorContains(t, err, "execute Helm postrenderer: exit status")
	require.Nil(t, got)
	require.NotContains(t, err.Error(), "private-stderr")
	require.NotContains(t, err.Error(), "private-manifest")
}
