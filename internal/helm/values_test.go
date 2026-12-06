package helm

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func valueFixture(t *testing.T, path string) *string {
	t.Helper()
	data, err := os.ReadFile("testdata/values/" + path)
	require.NoError(t, err)
	return new(string(data))
}

func TestPrepareValuesMerge(t *testing.T) {
	options := ValuesOptions{Values: []*string{
		nil, new(""), valueFixture(t, "first.yaml"), valueFixture(t, "second.yaml"),
	}}
	got, err := PrepareValues(options)
	require.NoError(t, err)
	require.Equal(t, map[string]any{
		"nested": map[string]any{"keep": "original", "replace": "new"},
		"scalar": map[string]any{"child": "new"},
		"list":   []any{"new", "second"}, "nullified": nil, "swap": "new",
	}, got)
	got["nested"].(map[string]any)["keep"] = "changed"
	second, err := PrepareValues(options)
	require.NoError(t, err)
	require.Equal(t, "original", second["nested"].(map[string]any)["keep"])
	empty, err := PrepareValues(ValuesOptions{})
	require.NoError(t, err)
	require.Equal(t, map[string]any{}, empty)
}

func TestPrepareValuesOverrideOrder(t *testing.T) {
	options := ValuesOptions{
		Values: []*string{new("nested: {value: yaml}")},
		Set: []SetValue{
			{Name: "nested.value", Value: new("first")},
			{Name: "nested.value", Value: new("second")},
		},
		SetList: []SetListValue{
			{Name: new("nested.value"), Value: []*string{new("earlier")}},
			{Name: new("nested.value"), Value: []*string{new("list")}},
		},
		SetSensitive: []SensitiveSetValue{
			{Name: "nested.value", Value: "earlier"},
			{Name: "nested.value", Value: "sensitive"},
		},
		SetWO: []SensitiveSetValue{
			{Name: "nested.value", Value: "final"}, {Name: "nested.value", Value: "last"},
		},
	}
	for _, want := range []any{"last", "sensitive", []any{"list"}, "second", "yaml"} {
		got, err := PrepareValues(options)
		require.NoError(t, err)
		require.Equal(t, map[string]any{"nested": map[string]any{"value": want}}, got)
		switch {
		case options.SetWO != nil:
			options.SetWO = nil
		case options.SetSensitive != nil:
			options.SetSensitive = nil
		case options.SetList != nil:
			options.SetList = nil
		default:
			options.Set = nil
		}
	}
}

func TestPrepareValuesStrvals(t *testing.T) {
	got, err := PrepareValues(ValuesOptions{Set: []SetValue{
		{Name: `escaped\.name`, Value: new(`escaped\,comma`)},
		{Name: "items[1].value", Value: new("TRUE")},
		{Name: "list", Value: new("{1,false,null,01}")},
		{Name: "null", Value: new("NULL")},
		{Name: "zero", Value: new("0"), Type: new("auto")},
		{Name: "max", Value: new("9223372036854775807")},
		{Name: "negative", Value: new("-1")},
		{Name: "literal.scalar", Value: new("false"), Type: new("literal")},
		{Name: "overflow", Value: new("9223372036854775808")},
		{Name: "string", Value: new("true"), Type: new("string")},
		{Name: "empty"},
		{Name: "explicit", Value: new("")},
		{Name: "a.b", Value: new("{nested: [1, true]}"), Type: new("literal")},
	}})
	require.NoError(t, err)
	require.Equal(t, map[string]any{
		"escaped.name": "escaped,comma", "items": []any{nil, map[string]any{"value": true}},
		"list": []any{int64(1), false, nil, "01"}, "null": nil, "zero": int64(0),
		"overflow": "9223372036854775808", "string": "true", "empty": "", "explicit": "",
		"a.b": map[string]any{"nested": []any{float64(1), true}},
		"max": int64(9223372036854775807), "negative": int64(-1), "literal.scalar": false,
	}, got)
	deep := strings.Repeat("nested.", 40) + "value"
	got, err = PrepareValues(ValuesOptions{Set: []SetValue{{Name: deep, Value: new("1")}}})
	require.Error(t, err)
	require.Nil(t, got)
	got, err = PrepareValues(ValuesOptions{Set: []SetValue{
		{Name: "example.com/key:value", Value: new("plain"), Type: new("literal")},
		{Name: "multiline", Value: new("|\n  first\n  second"), Type: new("literal")},
	}})
	require.NoError(t, err)
	require.Equal(t, map[string]any{
		"example.com/key:value": "plain",
		"multiline":             "first\nsecond",
	}, got)
	got, err = PrepareValues(ValuesOptions{Set: []SetValue{
		{Name: "key", Value: new("first\ninjected: second"), Type: new("literal")},
	}})
	require.Error(t, err)
	require.Nil(t, got)
}

func TestPrepareValuesLists(t *testing.T) {
	got, err := PrepareValues(ValuesOptions{SetList: []SetListValue{
		{Name: new("typed"), Value: []*string{new("1"), nil, new("TRUE"), new("null")}},
		{Name: new("split"), Value: []*string{new("a,b"), new(`c\,d`)}},
		{Name: new("empty"), Value: []*string{}},
		{Name: new("braces"), Value: []*string{new(`a\}b`)}},
		{Value: []*string{new("ignored")}},
	}})
	require.NoError(t, err)
	require.Equal(t, map[string]any{
		"typed": []any{int64(1), true, nil}, "split": []any{"a", "b", "c,d"},
		"empty": []any{""}, "braces": []any{"a}b"},
	}, got)
}

func TestPrepareValuesErrorsHideValues(t *testing.T) {
	for _, options := range []ValuesOptions{
		{Values: []*string{new("[private-secret]")}},
		{Values: []*string{new("private-secret")}},
		{Values: []*string{new("private-secret: .nan")}},
		{SetList: []SetListValue{
			{Name: new("private-secret"), Value: []*string{new("a}b")}},
		}},
		{Values: []*string{new("private-secret: [")}},
		{Set: []SetValue{{Name: "a[private-secret", Value: new("private-secret")}}},
		{Set: []SetValue{{Name: "private-secret", Value: new("["), Type: new("literal")}}},
		{SetSensitive: []SensitiveSetValue{
			{Name: "private-secret", Value: "private-secret", Type: new("literal")},
		}},
		{SetWO: []SensitiveSetValue{
			{Name: "private-secret", Value: "private-secret", Type: new("unknown")},
		}},
		{SetList: []SetListValue{
			{Name: new("private-secret["), Value: []*string{new("private-secret")}},
		}},
	} {
		got, err := PrepareValues(options)
		require.Error(t, err)
		require.Nil(t, got)
		require.NotContains(t, err.Error(), "private-secret")
	}
}

func TestPrepareValuesEmptyDocuments(t *testing.T) {
	for _, document := range []string{"", "null", "~", "# comment\n", " \n  ", "---\n"} {
		t.Run(document, func(t *testing.T) {
			got, err := PrepareValues(ValuesOptions{Values: []*string{
				new("nested: {keep: yes, replace: old}\n"), new(document),
				new("nested: {replace: null}\n"),
			}})
			require.NoError(t, err)
			require.Equal(t, map[string]any{
				"nested": map[string]any{"keep": true, "replace": nil},
			}, got)
		})
	}
}

func TestPrepareValuesSensitiveLiteralMode(t *testing.T) {
	got, err := PrepareValues(ValuesOptions{
		SetSensitive: []SensitiveSetValue{{
			Name: "exact.key", Value: "[1, true, scalar]", Type: new("literal"),
		}},
		AllowSensitiveLiteral: true,
	})
	require.NoError(t, err)
	require.Equal(t, map[string]any{"exact.key": []any{float64(1), true, "scalar"}}, got)
	got, err = PrepareValues(ValuesOptions{Set: []SetValue{{
		Name: "large[65537]", Value: new("one"),
	}}})
	require.Error(t, err)
	require.Nil(t, got)
}
