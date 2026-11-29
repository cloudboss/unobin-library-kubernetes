package testutil

import (
	"crypto/sha256"
	"encoding/binary"
	"sync"
	"testing"

	"github.com/cloudboss/unobin/pkg/lang"
	"github.com/cloudboss/unobin/pkg/runtime"
	"github.com/stretchr/testify/require"
)

type cachedConstraintEntries struct {
	entries []lang.ConstraintEntry
	errs    []string
}

var (
	constraintCacheMu sync.Mutex
	constraintCache   = map[[32]byte]cachedConstraintEntries{}
)

func CheckConstraints(
	t *testing.T, schema *runtime.TypeSchema, inputs map[string]any,
) []string {
	t.Helper()
	entries := parsedConstraintEntries(t, schema.Constraints)
	eval := func(expr lang.Expr, bindings []lang.EachBinding) (any, error) {
		ctx := &runtime.EvalContext{Inputs: inputs, MissingAsNull: true}
		runtime.ApplyBindings(ctx, bindings)
		return runtime.Eval(expr, ctx)
	}
	return lang.CheckConstraintEntries(entries, inputs, eval, lang.DisplayNodeRelative).Messages()
}

func parsedConstraintEntries(t *testing.T, specs []lang.ConstraintSpec) []lang.ConstraintEntry {
	t.Helper()
	key := constraintSpecsKey(specs)

	constraintCacheMu.Lock()
	cached, ok := constraintCache[key]
	constraintCacheMu.Unlock()
	if !ok {
		entries, errs := lang.ParseSpecs(specs)
		cached = cachedConstraintEntries{entries: entries, errs: errs.Messages()}
		constraintCacheMu.Lock()
		constraintCache[key] = cached
		constraintCacheMu.Unlock()
	}

	require.Empty(t, cached.errs)
	return cached.entries
}

func constraintSpecsKey(specs []lang.ConstraintSpec) [32]byte {
	h := sha256.New()
	var lenBuf [8]byte
	writeString := func(s string) {
		binary.LittleEndian.PutUint64(lenBuf[:], uint64(len(s)))
		_, _ = h.Write(lenBuf[:])
		_, _ = h.Write([]byte(s))
	}
	binary.LittleEndian.PutUint64(lenBuf[:], uint64(len(specs)))
	_, _ = h.Write(lenBuf[:])
	for _, spec := range specs {
		writeString(spec.Kind)
		writeString(spec.When)
		writeString(spec.Require)
		writeString(spec.Message)
		writeString(spec.ForEach)
		binary.LittleEndian.PutUint64(lenBuf[:], uint64(len(spec.Fields)))
		_, _ = h.Write(lenBuf[:])
		for _, field := range spec.Fields {
			writeString(field)
		}
		binary.LittleEndian.PutUint64(lenBuf[:], uint64(len(spec.ForEachLevels)))
		_, _ = h.Write(lenBuf[:])
		for _, level := range spec.ForEachLevels {
			writeString(level.Name)
			writeString(level.In)
		}
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}
