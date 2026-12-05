package helm

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/release"
)

type CoalescingOptions struct {
	Current     *release.Release
	ResetValues bool
	ReuseValues bool
	Lint        bool
}

type PreparedCoalescing struct {
	Chart  *chart.Chart
	Values map[string]any
	// EffectiveValues is for comparison; actions must receive the original Values.
	EffectiveValues chartutil.Values
}

func PrepareCoalescing(
	ch *chart.Chart, values map[string]any, options CoalescingOptions,
) (*PreparedCoalescing, error) {
	result, err := prepareCoalescing(ch, values, options)
	if err != nil {
		return nil, protectedError("prepare Helm coalescing", err)
	}
	return result, nil
}

func prepareCoalescing(
	ch *chart.Chart, values map[string]any, options CoalescingOptions,
) (*PreparedCoalescing, error) {
	original, err := detachChart(ch)
	if err != nil {
		return nil, err
	}
	inputs, err := detachValues(values)
	if err != nil {
		return nil, err
	}
	if options.Lint {
		if err := compatibleTables(inputs, original.Values); err != nil {
			return nil, err
		}
		if _, err := desiredCoalescing(original, inputs, true); err != nil {
			return nil, err
		}
	}
	scratch, err := detachChart(original)
	if err != nil {
		return nil, err
	}
	operands, err := detachValues(inputs)
	if err != nil {
		return nil, err
	}
	if options.Current != nil && !options.ResetValues {
		current := options.Current
		switch {
		case options.ReuseValues:
			old, err := detachChart(current.Chart)
			if err != nil {
				return nil, err
			}
			oldConfig, err := detachValues(current.Config)
			if err != nil {
				return nil, err
			}
			oldValues, err := guardedChartValues(old, oldConfig, false)
			if err != nil {
				return nil, err
			}
			operands, err = guardedTables(operands, oldConfig, false)
			if err != nil {
				return nil, err
			}
			scratch.Values = oldValues
		case len(operands) == 0 && len(current.Config) > 0:
			operands, err = detachValues(current.Config)
			if err != nil {
				return nil, err
			}
		}
	}
	effective, err := desiredCoalescing(scratch, operands, false)
	if err != nil {
		return nil, err
	}
	return &PreparedCoalescing{Chart: original, Values: inputs, EffectiveValues: effective}, nil
}

func desiredCoalescing(
	ch *chart.Chart, values map[string]any, lint bool,
) (chartutil.Values, error) {
	scratch, err := detachChart(ch)
	if err != nil {
		return nil, err
	}
	if err := selectDependencies(scratch, values, ""); err != nil {
		return nil, err
	}
	if err := importDependencies(scratch); err != nil {
		return nil, err
	}
	effective, err := guardedChartValues(scratch, values, false)
	if err != nil {
		return nil, err
	}
	if lint {
		_, err = guardedChartValues(scratch, effective, false)
	}
	return effective, err
}

func compatibleTables(destination, source map[string]any) error {
	for key, incoming := range source {
		existing, exists := destination[key]
		if !exists || existing == nil || incoming == nil {
			continue
		}
		destTable, destOK := existing.(map[string]any)
		sourceTable, sourceOK := incoming.(map[string]any)
		if destOK != sourceOK {
			return errors.New("incompatible Helm table operands")
		}
		if destOK {
			if err := compatibleTables(destTable, sourceTable); err != nil {
				return err
			}
		}
	}
	return nil
}

func guardedTables(destination, source map[string]any, merge bool) (map[string]any, error) {
	if err := compatibleTables(destination, source); err != nil {
		return nil, err
	}
	if merge {
		return chartutil.MergeTables(destination, source), nil
	}
	return chartutil.CoalesceTables(destination, source), nil
}

func guardedChartValues(
	ch *chart.Chart, values map[string]any, merge bool,
) (chartutil.Values, error) {
	inputs, err := detachValues(values)
	if err != nil {
		return nil, err
	}
	if inputs == nil {
		inputs = map[string]any{}
	}
	return guardedChartLevel(ch, inputs, merge)
}

func guardedChartLevel(
	ch *chart.Chart, inputs map[string]any, merge bool,
) (chartutil.Values, error) {
	defaults, err := detachValues(ch.Values)
	if err != nil {
		return nil, err
	}
	if err := compatibleTables(inputs, defaults); err != nil {
		return nil, err
	}
	for _, child := range ch.Dependencies() {
		dest, destOK := inputs[child.Name()].(map[string]any)
		src, srcOK := defaults[child.Name()].(map[string]any)
		if destOK && srcOK {
			inputs[child.Name()], err = guardedTables(dest, src, true)
			if err != nil {
				return nil, err
			}
			delete(defaults, child.Name())
		}
	}
	shallow := &chart.Chart{Metadata: ch.Metadata, Values: defaults}
	var local chartutil.Values
	if merge {
		local, err = chartutil.MergeValues(shallow, inputs)
	} else {
		local, err = chartutil.CoalesceValues(shallow, inputs)
	}
	if err != nil {
		return nil, err
	}
	// Public value APIs copy inputs; preserve Helm's nested global references between levels.
	replaceTableContents(inputs, local.AsMap())
	local = inputs
	for _, child := range ch.Dependencies() {
		childValues := map[string]any{}
		if value, exists := local[child.Name()]; exists {
			var ok bool
			childValues, ok = value.(map[string]any)
			if !ok {
				return nil, errors.New("invalid Helm child values")
			}
		}
		if err := propagateGlobals(childValues, local); err != nil {
			return nil, err
		}
		childResult, err := guardedChartLevel(child, childValues, merge)
		if err != nil {
			return nil, err
		}
		local[child.Name()] = childResult.AsMap()
	}
	return local, nil
}

func replaceTableContents(destination, source map[string]any) {
	for key := range destination {
		if _, exists := source[key]; !exists {
			delete(destination, key)
		}
	}
	for key, value := range source {
		existing, existingOK := destination[key].(map[string]any)
		incoming, incomingOK := value.(map[string]any)
		if existingOK && incomingOK && existing != nil && incoming != nil {
			replaceTableContents(existing, incoming)
			value = existing
		}
		destination[key] = value
	}
}

func propagateGlobals(destination, source map[string]any) error {
	dest, destExists := destination[chartutil.GlobalKey]
	destTable, destOK := dest.(map[string]any)
	if destExists && !destOK {
		return nil
	}
	src, sourceExists := source[chartutil.GlobalKey]
	sourceTable, sourceOK := src.(map[string]any)
	if sourceExists && !sourceOK {
		return nil
	}
	if destTable == nil {
		destTable = map[string]any{}
	}
	for key, value := range sourceTable {
		incoming, incomingOK := value.(map[string]any)
		existing, exists := destTable[key]
		existingTable, existingOK := existing.(map[string]any)
		if exists && incomingOK != existingOK {
			return errors.New("incompatible Helm global operands")
		}
		if incomingOK {
			copy := make(map[string]any, len(incoming))
			maps.Copy(copy, incoming)
			value = copy
			if existingOK {
				var err error
				value, err = guardedTables(copy, existingTable, true)
				if err != nil {
					return err
				}
			}
		}
		destTable[key] = value
	}
	destination[chartutil.GlobalKey] = destTable
	return nil
}

func detachValues(values map[string]any) (map[string]any, error) {
	if _, err := json.Marshal(values); err != nil {
		return nil, err
	}
	copy, err := detachValue(values)
	if err != nil {
		return nil, err
	}
	return copy.(map[string]any), nil
}

func detachValue(value any) (any, error) {
	switch v := value.(type) {
	case nil, bool, string, json.Number, float32, float64,
		int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return v, nil
	case map[string]any:
		if v == nil {
			return map[string]any(nil), nil
		}
		copy := make(map[string]any, len(v))
		for key, item := range v {
			detached, err := detachValue(item)
			if err != nil {
				return nil, err
			}
			copy[key] = detached
		}
		return copy, nil
	case []any:
		if v == nil {
			return []any(nil), nil
		}
		copy := make([]any, len(v))
		for i, item := range v {
			detached, err := detachValue(item)
			if err != nil {
				return nil, err
			}
			copy[i] = detached
		}
		return copy, nil
	default:
		return nil, errors.New("unsupported Helm conversion data")
	}
}

func detachChart(ch *chart.Chart) (*chart.Chart, error) {
	return detachChartTree(ch, map[*chart.Chart]bool{})
}

func detachChartTree(ch *chart.Chart, active map[*chart.Chart]bool) (*chart.Chart, error) {
	if ch == nil || ch.Metadata == nil || active[ch] {
		return nil, errors.New("invalid Helm chart tree")
	}
	active[ch] = true
	defer delete(active, ch)
	values, err := detachValues(ch.Values)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(ch)
	if err != nil {
		return nil, err
	}
	copy := &chart.Chart{}
	if err := json.Unmarshal(data, copy); err != nil {
		return nil, err
	}
	copy.Values = values
	metadata := *ch.Metadata
	copy.Metadata = &metadata
	metadata.Sources = slices.Clone(ch.Metadata.Sources)
	metadata.Keywords = slices.Clone(ch.Metadata.Keywords)
	metadata.Annotations = maps.Clone(ch.Metadata.Annotations)
	metadata.Maintainers = slices.Clone(ch.Metadata.Maintainers)
	for i, maintainer := range metadata.Maintainers {
		if maintainer != nil {
			copy := *maintainer
			metadata.Maintainers[i] = &copy
		}
	}
	metadata.Dependencies, err = detachDependencies(ch.Metadata.Dependencies)
	if err != nil {
		return nil, err
	}
	if copy.Lock != nil {
		lock := *ch.Lock
		copy.Lock = &lock
		copy.Lock.Dependencies, err = detachDependencies(ch.Lock.Dependencies)
		if err != nil {
			return nil, err
		}
	}
	if ch.Raw != nil {
		data, err = json.Marshal(ch.Raw)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &copy.Raw); err != nil {
			return nil, err
		}
	}
	for _, child := range ch.Dependencies() {
		detached, err := detachChartTree(child, active)
		if err != nil {
			return nil, err
		}
		copy.AddDependency(detached)
	}
	return copy, nil
}

func detachDependencies(declarations []*chart.Dependency) ([]*chart.Dependency, error) {
	result := slices.Clone(declarations)
	for i, declaration := range declarations {
		if declaration == nil {
			return nil, errors.New("invalid Helm dependency declaration")
		}
		copy := *declaration
		copy.Tags = slices.Clone(declaration.Tags)
		copy.ImportValues = slices.Clone(declaration.ImportValues)
		for j, value := range declaration.ImportValues {
			if entry, ok := value.(map[string]string); ok {
				copy.ImportValues[j] = maps.Clone(entry)
				continue
			}
			detached, err := detachValue(value)
			if err != nil {
				return nil, err
			}
			copy.ImportValues[j] = detached
		}
		result[i] = &copy
	}
	return result, nil
}
