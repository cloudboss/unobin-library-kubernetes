package helm

import (
	"encoding/json"
	"fmt"
	"strings"

	"helm.sh/helm/v3/pkg/strvals"
	"sigs.k8s.io/yaml"
)

type SetValue struct {
	Name  string
	Value *string
	Type  *string
}

type SensitiveSetValue struct {
	Name  string
	Value string `ub:",sensitive"`
	Type  *string
}

type SetListValue struct {
	Name  *string
	Value []*string
}

type ValuesOptions struct {
	Values                []*string `ub:",sensitive"`
	Set                   []SetValue
	SetList               []SetListValue
	SetSensitive          []SensitiveSetValue
	SetWO                 []SensitiveSetValue
	AllowSensitiveLiteral bool
}

func PrepareValues(options ValuesOptions) (map[string]any, error) {
	result := map[string]any{}
	for _, value := range options.Values {
		if value == nil || *value == "" {
			continue
		}
		var parsed map[string]any
		if err := yaml.Unmarshal([]byte(*value), &parsed); err != nil {
			return nil, protectedError("parse Helm values YAML", err)
		}
		mergeValues(result, parsed)
	}
	for _, value := range options.Set {
		if err := applySet(result, value.Name, deref(value.Value), value.Type, true); err != nil {
			return nil, protectedError("parse Helm set override", err)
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
			return nil, protectedError("parse Helm set-list override", err)
		}
	}
	for _, value := range options.SetSensitive {
		err := applySet(result, value.Name, value.Value, value.Type, options.AllowSensitiveLiteral)
		if err != nil {
			return nil, protectedError("parse Helm set-sensitive override", err)
		}
	}
	for _, value := range options.SetWO {
		if err := applySet(result, value.Name, value.Value, value.Type, false); err != nil {
			return nil, protectedError("parse Helm set-wo override", err)
		}
	}
	if _, err := json.Marshal(result); err != nil {
		return nil, protectedError("encode Helm values", err)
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
			parsed := map[string]any{}
			if err := yaml.Unmarshal([]byte(name+": "+value), &parsed); err != nil {
				return err
			}
			values[name] = parsed[name]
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
