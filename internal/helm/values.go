package helm

import (
	"encoding/json"
	"fmt"
	"strings"

	"helm.sh/helm/v3/pkg/strvals"
	"sigs.k8s.io/yaml"
)

// SetValue overrides one chart value path using Helm value parsing rules.
type SetValue struct {
	// Name sets the Helm value path or top-level key in literal mode.
	Name string
	// Value sets the override value string.
	Value *string
	// Type sets the value parser mode: auto, string, or literal.
	Type *string
}

// SensitiveSetValue overrides one sensitive chart value path.
type SensitiveSetValue struct {
	// Name sets the Helm value path or top-level key in literal mode.
	Name string
	// Value sets the sensitive override value string.
	Value string `ub:",sensitive"`
	// Type sets the value parser mode: auto, string, or literal.
	Type *string
}

// SetListValue overrides one chart value path with a list of items.
type SetListValue struct {
	// Name sets the Helm value path.
	Name *string
	// Value sets the ordered list items.
	Value []*string
}

type ValuesOptions struct {
	Values       []*string `ub:",sensitive"`
	Set          []SetValue
	SetList      []SetListValue
	SetSensitive []SensitiveSetValue
	SetWO        []SensitiveSetValue
}

func PrepareValues(options ValuesOptions) (map[string]any, error) {
	secrets := valuesSecrets(options)
	result := map[string]any{}
	for _, value := range options.Values {
		if value == nil || *value == "" {
			continue
		}
		var parsed map[string]any
		if err := yaml.Unmarshal([]byte(*value), &parsed); err != nil {
			return nil, redactError("parse Helm values YAML", err, secrets...)
		}
		mergeValues(result, parsed)
	}
	for _, value := range options.Set {
		if err := applySet(result, value.Name, deref(value.Value), value.Type, true); err != nil {
			return nil, redactError("parse Helm set override", err, secrets...)
		}
	}
	for _, value := range options.SetList {
		parts := make([]string, 0, len(value.Value))
		for _, item := range value.Value {
			if item != nil {
				parts = append(parts, *item)
			}
		}
		input := deref(value.Name) + "={" + strings.Join(parts, ",") + "}"
		if err := strvals.ParseInto(input, result); err != nil {
			return nil, redactError("parse Helm set-list override", err, secrets...)
		}
	}
	for _, value := range options.SetSensitive {
		if err := applySet(result, value.Name, value.Value, value.Type, true); err != nil {
			return nil, redactError("parse Helm set-sensitive override", err, secrets...)
		}
	}
	for _, value := range options.SetWO {
		if err := applySet(result, value.Name, value.Value, value.Type, false); err != nil {
			return nil, redactError("parse Helm set-wo override", err, secrets...)
		}
	}
	if _, err := json.Marshal(result); err != nil {
		return nil, redactError("encode Helm values", err, secrets...)
	}
	return result, nil
}

func applySet(
	values map[string]any, name, value string, kind *string, allowLiteral bool,
) error {
	mode := "auto"
	set(&mode, kind)
	switch mode {
	case "auto":
		return strvals.ParseInto(name+"="+value, values)
	case "string":
		return strvals.ParseIntoString(name+"="+value, values)
	case "literal":
		if allowLiteral {
			var parsed any
			if err := yaml.Unmarshal([]byte(value), &parsed); err != nil {
				return err
			}
			values[name] = parsed
			return nil
		}
	}
	return fmt.Errorf("unsupported override type")
}

func mergeValues(destination, source map[string]any) {
	for key, value := range source {
		incoming, incomingMap := value.(map[string]any)
		existing, existingMap := destination[key].(map[string]any)
		if incomingMap && existingMap {
			mergeValues(existing, incoming)
		} else {
			destination[key] = value
		}
	}
}

func deref[T any](value *T) T {
	var result T
	set(&result, value)
	return result
}
