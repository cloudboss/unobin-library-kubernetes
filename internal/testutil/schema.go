package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/cloudboss/unobin/pkg/goschema"
	"github.com/cloudboss/unobin/pkg/runtime"
	"github.com/stretchr/testify/require"
)

var schemas sync.Map

type schemaResult struct {
	schema   *runtime.LibrarySchema
	warnings []string
	err      error
}

var unobinModuleRoot = sync.OnceValues(func() (goschema.ModuleRoot, error) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}",
		"github.com/cloudboss/unobin").Output()
	return goschema.ModuleRoot{
		Path: "github.com/cloudboss/unobin", Dir: strings.TrimSpace(string(out)),
	}, err
})

func UnobinModuleRoot(t *testing.T) goschema.ModuleRoot {
	t.Helper()
	root, err := unobinModuleRoot()
	require.NoError(t, err)
	require.NotEmpty(t, root.Dir)
	return root
}

func LibraryModuleRoot(t *testing.T) goschema.ModuleRoot {
	t.Helper()
	dir, err := os.Getwd()
	require.NoError(t, err)
	for {
		data, readErr := os.ReadFile(filepath.Join(dir, "go.mod"))
		if readErr == nil {
			for line := range strings.SplitSeq(string(data), "\n") {
				if path, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
					return goschema.ModuleRoot{Path: strings.TrimSpace(path), Dir: dir}
				}
			}
			t.Fatalf("missing module directive in %s", dir)
		}
		parent := filepath.Dir(dir)
		require.NotEqual(t, dir, parent, "go.mod not found above working directory")
		dir = parent
	}
}

func ReadLibrarySchema(t *testing.T, dir string) *runtime.LibrarySchema {
	t.Helper()
	absolute, err := filepath.Abs(dir)
	require.NoError(t, err)
	moduleRoot, sdkRoot := LibraryModuleRoot(t), UnobinModuleRoot(t)
	read, _ := schemas.LoadOrStore(absolute, sync.OnceValue(func() schemaResult {
		schema, warnings, err := goschema.Read(absolute, moduleRoot, sdkRoot)
		return schemaResult{schema: schema, warnings: warnings, err: err}
	}))
	result := read.(func() schemaResult)()
	require.NoError(t, result.err)
	require.Empty(t, result.warnings)
	return result.schema
}
