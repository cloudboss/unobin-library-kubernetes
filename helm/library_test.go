package helm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudboss/unobin/pkg/check"
	"github.com/cloudboss/unobin/pkg/lang/syntax"
	"github.com/cloudboss/unobin/pkg/libraryapi"
	"github.com/cloudboss/unobin/pkg/runtime"
	"github.com/cloudboss/unobin/pkg/sdk/cfg"
	"github.com/stretchr/testify/require"

	config "github.com/cloudboss/unobin-library-kubernetes/config/helm"
	"github.com/cloudboss/unobin-library-kubernetes/internal/testutil"
)

func TestLibrary(t *testing.T) {
	lib := Library()
	require.Equal(t, "helm", lib.Name)
	require.Empty(t, lib.Actions)
	require.NoError(t, libraryapi.Check(lib.Compatibility.RequiredAPI, libraryapi.Current()))
	view, err := cfg.View(config.LibraryConfiguration())
	require.NoError(t, err)
	schema := testutil.ReadLibrarySchema(t, ".")
	require.Equal(t, view.Identity, schema.ConfigurationIdentity)
	require.Equal(t, view.SchemaDigest, schema.ConfigurationDigest)
	require.Equal(t, view.NonpersistentPaths, schema.ConfigurationNonpersistentPaths)
	require.Empty(t, schema.Actions)
}

func templateLibrary(t *testing.T) *runtime.Library {
	t.Helper()
	lib := Library()
	lib.Schema = testutil.ReadLibrarySchema(t, ".")
	return lib
}

func templateBody(t *testing.T, path string) syntax.FactoryBody {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	parsed, err := syntax.ParseSource("factory.ub", data)
	require.NoError(t, err)
	require.Empty(t, syntax.ValidateFile(parsed).Messages())
	return parsed.Factory.Body
}

func TestTemplateCompiledInputs(t *testing.T) {
	lib := templateLibrary(t)
	paths, err := filepath.Glob("testdata/ub/template-*.ub")
	require.NoError(t, err)
	for _, path := range paths {
		if strings.Contains(path, "evaluated") || strings.Contains(path, "deferred") ||
			strings.Contains(path, "sensitivity") {
			continue
		}
		t.Run(filepath.Base(path), func(t *testing.T) {
			checker := check.NewSyntax(templateBody(t, path),
				map[string]*runtime.Library{"helm": lib}, nil, "")
			messages := append(checker.References(nil).Messages(),
				checker.LiteralConstraints().Messages()...)
			if strings.Contains(path, "invalid-") {
				require.NotEmpty(t, messages)
				if strings.Contains(path, "enum") || strings.Contains(path, "name") {
					require.Contains(t, strings.Join(messages, " "), "constraints[")
				}
			} else {
				require.Empty(t, messages)
			}
		})
	}
	input := lib.Schema.DataSources["template"]
	for _, name := range []string{"", "UPPER", "trailing-", strings.Repeat("a", 54)} {
		messages := testutil.CheckConstraints(t, input,
			map[string]any{"chart": "missing", "name": name})
		require.NotEmpty(t, messages)
		require.Contains(t, strings.Join(messages, " "), "constraints[0]")
	}
	for _, name := range []string{"valid.release", strings.Repeat("a", 53)} {
		require.Empty(t, testutil.CheckConstraints(t, input,
			map[string]any{"chart": "missing", "name": name}))
	}
	for _, field := range []string{"set", "set-sensitive", "set-wo"} {
		for _, kind := range []any{nil, "auto", "string", "literal", "", "unknown"} {
			messages := testutil.CheckConstraints(t, input, map[string]any{
				"chart": "missing", "name": "valid",
				field: []any{map[string]any{"name": "key", "value": "value", "type": kind}},
			})
			invalid := kind == "" || kind == "unknown" || (field == "set-wo" && kind == "literal")
			if invalid {
				require.NotEmpty(t, messages, "%s %v", field, kind)
			} else {
				require.Empty(t, messages, "%s %v", field, kind)
			}
		}
	}
	require.NotEmpty(t, lib.Schema.DataSources["template"].Defaults)
	releaseSchema := lib.Schema.Resources["release"]
	require.NotEmpty(t, releaseSchema.Defaults)
	for _, bad := range []map[string]any{
		{"chart": "chart", "name": "valid", "timeout": int64(0)},
		{"chart": "chart", "name": "valid", "timeout": int64(-1)},
		{"chart": "chart", "name": "valid", "max-history": int64(-1)},
	} {
		require.NotEmpty(t, testutil.CheckConstraints(t, releaseSchema, bad), bad)
	}
	for _, good := range []map[string]any{
		{"chart": "chart", "name": "valid", "timeout": int64(1)},
		{"chart": "chart", "name": "valid", "max-history": int64(0)},
	} {
		require.Empty(t, testutil.CheckConstraints(t, releaseSchema, good), good)
	}
}
