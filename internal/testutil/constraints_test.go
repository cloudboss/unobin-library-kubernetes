package testutil

import (
	"testing"

	"github.com/cloudboss/unobin/pkg/lang"
	"github.com/cloudboss/unobin/pkg/runtime"
	"github.com/stretchr/testify/require"
)

func TestCheckConstraintsCachesByContent(t *testing.T) {
	schema := &runtime.TypeSchema{Constraints: []lang.ConstraintSpec{{
		Kind: "predicate", When: "true", Require: "input.count > 0",
		Message: "count must be positive",
	}}}
	inputs := map[string]any{"count": int64(1)}
	require.Empty(t, CheckConstraints(t, schema, inputs))
	first := parsedConstraintEntries(t, schema.Constraints)
	copy := append([]lang.ConstraintSpec(nil), schema.Constraints...)
	require.Same(t, &first[0], &parsedConstraintEntries(t, copy)[0])

	schema.Constraints[0].Require = "input.count > 1"
	problems := CheckConstraints(t, schema, inputs)
	require.Len(t, problems, 1)
	require.Contains(t, problems[0], "count must be positive")
	require.NotSame(t, &first[0], &parsedConstraintEntries(t, schema.Constraints)[0])
	schema.Constraints[0].Message = "count must exceed one"
	problems = CheckConstraints(t, schema, inputs)
	require.Len(t, problems, 1)
	require.Contains(t, problems[0], "count must exceed one")

	schema.Constraints = nil
	require.Empty(t, CheckConstraints(t, schema, inputs))
}
