package helm

import (
	"fmt"
	"log"
	"strings"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
)

func selectDependencies(ch *chart.Chart, values map[string]any, path string) error {
	if ch.Metadata.Dependencies == nil {
		return nil
	}
	children := []*chart.Chart{}
	for _, existing := range ch.Dependencies() {
		declared := false
		for _, dependency := range ch.Metadata.Dependencies {
			if matchesDependency(existing, dependency) {
				declared = true
				break
			}
		}
		if !declared {
			children = append(children, existing)
		}
	}
	for _, dependency := range ch.Metadata.Dependencies {
		for _, candidate := range ch.Dependencies() {
			if !matchesDependency(candidate, dependency) {
				continue
			}
			// Helm aliases share nested declarations within the detached scratch tree.
			child := *candidate
			metadata := *candidate.Metadata
			child.Metadata = &metadata
			if dependency.Alias != "" {
				child.Metadata.Name = dependency.Alias
			}
			children = append(children, &child)
			break
		}
		if dependency.Alias != "" {
			dependency.Name = dependency.Alias
		}
		dependency.Enabled = true
	}
	ch.SetDependencies(children...)
	effective, err := guardedChartValues(ch, values, false)
	if err != nil {
		return err
	}
	tags, _ := effective.Table("tags")
	disabled := map[string]bool{}
	for _, dependency := range ch.Metadata.Dependencies {
		hasTrue, hasFalse := false, false
		for _, tag := range dependency.Tags {
			value, exists := tags[tag]
			if enabled, ok := value.(bool); ok {
				hasTrue = hasTrue || enabled
				hasFalse = hasFalse || !enabled
			} else if exists {
				log.Printf("Warning: Tag '%s' for chart %s returned non-bool value", tag, dependency.Name)
			}
		}
		dependency.Enabled = hasTrue || !hasFalse
		for condition := range strings.SplitSeq(strings.TrimSpace(dependency.Condition), ",") {
			if condition == "" {
				continue
			}
			value, err := effective.PathValue(path + condition)
			if err != nil {
				if _, missing := err.(chartutil.ErrNoValue); !missing {
					log.Printf("Warning: PathValue returned error %v", err)
				}
				continue
			}
			if enabled, ok := value.(bool); ok {
				dependency.Enabled = enabled
				break
			}
			log.Printf("Warning: Condition path '%s' for chart %s returned non-bool value",
				condition, dependency.Name)
		}
		if !dependency.Enabled {
			disabled[dependency.Name] = true
		}
	}
	active := []*chart.Chart{}
	for _, child := range ch.Dependencies() {
		if disabled[child.Name()] {
			continue
		}
		if err := selectDependencies(child, effective, path+child.Name()+"."); err != nil {
			return err
		}
		active = append(active, child)
	}
	var declarations []*chart.Dependency
	for _, dependency := range ch.Metadata.Dependencies {
		if !disabled[dependency.Name] {
			declarations = append(declarations, dependency)
		}
	}
	ch.Metadata.Dependencies = declarations
	ch.SetDependencies(active...)
	return nil
}

func matchesDependency(ch *chart.Chart, dependency *chart.Dependency) bool {
	return ch.Name() == dependency.Name &&
		chartutil.IsCompatibleRange(dependency.Version, ch.Metadata.Version)
}

func importDependencies(ch *chart.Chart) error {
	for _, child := range ch.Dependencies() {
		if err := importDependencies(child); err != nil {
			return err
		}
	}
	if ch.Metadata.Dependencies == nil {
		return nil
	}
	effective, err := guardedChartValues(ch, nil, true)
	if err != nil {
		return err
	}
	imports := map[string]any{}
	for _, dependency := range ch.Metadata.Dependencies {
		var normalized []any
		for _, declaration := range dependency.ImportValues {
			var child, parent string
			switch entry := declaration.(type) {
			case string:
				child, parent = "exports."+entry, "."
			case map[string]any:
				child, parent = fmt.Sprint(entry["child"]), fmt.Sprint(entry["parent"])
			default:
				continue
			}
			normalized = append(normalized, map[string]string{"child": child, "parent": parent})
			imported, err := effective.Table(dependency.Name + "." + child)
			if err != nil {
				log.Printf("Warning: ImportValues missing table from chart %s: %v", dependency.Name, err)
				continue
			}
			next := imported.AsMap()
			if parent != "." {
				parts := strings.Split(parent, ".")
				for i := len(parts) - 1; i >= 0; i-- {
					next = map[string]any{parts[i]: next}
				}
			}
			imports, err = guardedTables(imports, next, true)
			if err != nil {
				return err
			}
		}
		dependency.ImportValues = normalized
	}
	defaults, err := detachValues(effective.AsMap())
	if err != nil {
		return err
	}
	ch.Values, err = guardedTables(defaults, imports, true)
	return err
}
