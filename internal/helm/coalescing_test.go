package helm

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/kube/fake"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
	"sigs.k8s.io/yaml"
)

func coalescingChart(t *testing.T) *chart.Chart {
	t.Helper()
	ch, err := loader.Load("testdata/charts/coalescing")
	require.NoError(t, err)
	return ch
}

func TestPrepareCoalescingOrderedValuesRender(t *testing.T) {
	values, err := PrepareValues(ValuesOptions{Values: []*string{
		valueFixture(t, "coalescing-first.yaml"), valueFixture(t, "coalescing-second.yaml"),
		valueFixture(t, "coalescing-third.yaml"),
	}})
	require.NoError(t, err)
	want := map[string]any{
		"outer": map[string]any{"inner": map[string]any{"credential": "replacement"}},
		"list":  nil, "nil-to-list": []any{"second"},
	}
	require.Equal(t, want, values)
	prepared, err := PrepareCoalescing(coalescingChart(t), values, CoalescingOptions{})
	require.NoError(t, err)
	install := action.NewInstall(&action.Configuration{})
	install.ClientOnly, install.DryRun = true, true
	install.ReleaseName, install.Namespace = "application", "saved"
	result, err := install.Run(prepared.Chart, prepared.Values)
	require.NoError(t, err)
	var rendered map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(result.Manifest), &rendered))
	encoded, err := json.Marshal(want)
	require.NoError(t, err)
	require.Equal(t, map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"name": "coalescing"},
		"data":     map[string]any{"values": string(encoded)},
	}, rendered)
	require.Equal(t, want, values)
	require.Equal(t, want, result.Config)
}

func TestPrepareCoalescingLintChecksRawDesiredPath(t *testing.T) {
	current := &release.Release{Chart: coalescingNode("old", map[string]any{"outer": "old"})}
	options := CoalescingOptions{Current: current, ReuseValues: true}
	values := map[string]any{"outer": "override"}
	got, err := PrepareCoalescing(coalescingChart(t), values, options)
	require.NoError(t, err)
	require.Equal(t, chartutil.Values{"outer": "override"}, got.EffectiveValues)
	options.Lint = true
	got, err = PrepareCoalescing(coalescingChart(t), values, options)
	require.EqualError(t, err, "prepare Helm coalescing failed")
	require.Nil(t, got)
}

func coalescingNode(name string, values map[string]any, children ...*chart.Chart) *chart.Chart {
	ch := &chart.Chart{Metadata: &chart.Metadata{Name: name, Version: "1.0.0"}, Values: values}
	ch.SetDependencies(children...)
	return ch
}

func coalescingSnapshot(t *testing.T, ch *chart.Chart) string {
	t.Helper()
	var snapshot func(*chart.Chart) any
	snapshot = func(c *chart.Chart) any {
		children := []any{}
		for _, child := range c.Dependencies() {
			children = append(children, snapshot(child))
		}
		return []any{c, c.Raw, children}
	}
	data, err := json.Marshal(snapshot(ch))
	require.NoError(t, err)
	return string(data)
}

func TestPrepareCoalescingDependencies(t *testing.T) {
	logs := coalescingLogs(t)
	for _, alias := range []bool{false, true} {
		for _, disabled := range []bool{false, true} {
			for _, grandchild := range []bool{false, true} {
				child := coalescingNode("child", map[string]any{
					"outer": map[string]any{"credential": "chart-secret-canary"},
				})
				if grandchild {
					child = coalescingNode("child", nil, child)
				}
				key := "child"
				dep := &chart.Dependency{Name: key, Version: "1.x", Condition: "enabled"}
				if alias {
					dep.Alias = "alias"
					key = "alias"
				}
				override := map[string]any{"outer": "override-secret-canary"}
				if grandchild {
					override = map[string]any{"child": override}
				}
				ch := coalescingNode("parent", nil, child)
				ch.Metadata.Dependencies = []*chart.Dependency{dep}
				before := coalescingSnapshot(t, ch)
				got, err := PrepareCoalescing(ch, map[string]any{
					key: override, "enabled": !disabled,
				}, CoalescingOptions{})
				require.EqualError(t, err, "prepare Helm coalescing failed")
				require.Nil(t, got)
				require.Equal(t, before, coalescingSnapshot(t, ch))
			}
		}
	}
	require.NotContains(t, logs.String(), "secret-canary")
}

func TestPrepareCoalescingSelectionImportsAndGlobals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		values map[string]any
	}{
		{"default", nil},
		{"true tag", map[string]any{"tags": map[string]any{"one": false, "two": true}}},
		{"false tag", map[string]any{"tags": map[string]any{"one": false}}},
		{"non-bool tag", map[string]any{"tags": map[string]any{"one": "metadata"}}},
		{"non-table tags", map[string]any{"tags": "metadata"}},
		{"condition false", map[string]any{"enabled": false}},
		{"first bool", map[string]any{"enabled": "metadata", "second": false, "third": true}},
		{"recursive condition", map[string]any{"alias": map[string]any{"active": false}}},
		{"whole null global", map[string]any{"global": nil}},
		{"null global member", map[string]any{"global": map[string]any{"nil": nil}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			makeChart := func() *chart.Chart {
				grand := coalescingNode("grand", map[string]any{"answer": "grand"})
				child := coalescingNode("child", map[string]any{
					"exports": map[string]any{"bundle": map[string]any{"imported": "child"}},
					"nested":  map[string]any{"keep": nil},
					"global":  map[string]any{"child": "kept"},
				}, grand)
				child.Metadata.Dependencies = []*chart.Dependency{{
					Name: "grand", Version: "1.x", Condition: "active",
				}}
				ch := coalescingNode("parent", map[string]any{
					"global": map[string]any{"parent": "wins"},
					"alias":  map[string]any{"active": true, "nested": map[string]any{"keep": nil}},
				}, child)
				ch.Metadata.Dependencies = []*chart.Dependency{{
					Name: "child", Alias: "alias", Version: "1.x", Tags: []string{"one", "two"},
					Condition: "missing,enabled,second,third",
					ImportValues: []any{
						"bundle", map[string]any{"child": "exports.bundle", "parent": "nested.path"},
						map[string]any{"child": "missing", "parent": "."}, true,
					},
				}}
				return ch
			}
			ch := makeChart()
			before := coalescingSnapshot(t, ch)
			got, err := PrepareCoalescing(ch, tc.values, CoalescingOptions{})
			require.NoError(t, err)
			actual := makeChart()
			require.NoError(t, chartutil.ProcessDependenciesWithMerge(actual, tc.values))
			want, err := chartutil.CoalesceValues(actual, tc.values)
			require.NoError(t, err)
			require.Equal(t, want, got.EffectiveValues)
			require.Equal(t, before, coalescingSnapshot(t, ch))
			require.Equal(t, before, coalescingSnapshot(t, got.Chart))
			require.Equal(t, tc.values, got.Values)
		})
	}
}

func TestPrepareCoalescingWholeGlobalSkip(t *testing.T) {
	for _, global := range []any{"skip", nil} {
		ch := coalescingNode("parent", map[string]any{"global": global},
			coalescingNode("child", map[string]any{"answer": "kept"}))
		got, err := PrepareCoalescing(ch, nil, CoalescingOptions{})
		require.NoError(t, err)
		require.Equal(t, chartutil.Values{
			"global": global, "child": map[string]any{"answer": "kept"},
		}, got.EffectiveValues)
	}
}

func TestPrepareCoalescingGlobalPriority(t *testing.T) {
	makeChart := func() *chart.Chart {
		return coalescingNode("parent", map[string]any{
			"global": map[string]any{"a": map[string]any{"parent": "wins"}},
		}, coalescingNode("child", nil))
	}
	values := map[string]any{"child": map[string]any{"global": map[string]any{
		"a": map[string]any{"child": "kept", "parent": "loses"},
	}}}
	got, err := PrepareCoalescing(makeChart(), values, CoalescingOptions{})
	require.NoError(t, err)
	want, err := chartutil.CoalesceValues(makeChart(), values)
	require.NoError(t, err)
	require.Equal(t, chartutil.Values{
		"global": map[string]any{"a": map[string]any{"parent": "wins"}},
		"child": map[string]any{"global": map[string]any{
			"a": map[string]any{"parent": "wins", "child": "kept"},
		}},
	}, got.EffectiveValues)
	require.Equal(t, want, got.EffectiveValues)
}

func TestPrepareCoalescingNestedGlobalSharing(t *testing.T) {
	makeChart := func() *chart.Chart {
		return coalescingNode("parent", map[string]any{"global": map[string]any{
			"a": map[string]any{"nested": map[string]any{"parent": "wins"}},
		}}, coalescingNode("child", map[string]any{"global": map[string]any{
			"a": map[string]any{"nested": map[string]any{"child": "added"}},
		}}))
	}
	got, err := PrepareCoalescing(makeChart(), nil, CoalescingOptions{})
	require.NoError(t, err)
	want, err := chartutil.CoalesceValues(makeChart(), nil)
	require.NoError(t, err)
	require.Equal(t, want, got.EffectiveValues)
}

func TestPrepareCoalescingNestedGlobalSiblingConflict(t *testing.T) {
	logs := coalescingLogs(t)
	for _, reverse := range []bool{false, true} {
		first, second := any(map[string]any{"credential": "chart-secret-canary"}),
			any("override-secret-canary")
		if reverse {
			first, second = second, first
		}
		ch := coalescingNode("parent", map[string]any{"global": map[string]any{
			"a": map[string]any{"nested": map[string]any{"parent": "kept"}},
		}}, coalescingNode("one", map[string]any{"global": map[string]any{
			"a": map[string]any{"nested": map[string]any{"secret": first}},
		}}), coalescingNode("two", map[string]any{"global": map[string]any{
			"a": map[string]any{"nested": map[string]any{"secret": second}},
		}}))
		before := coalescingSnapshot(t, ch)
		got, err := PrepareCoalescing(ch, nil, CoalescingOptions{})
		require.EqualError(t, err, "prepare Helm coalescing failed")
		require.Nil(t, got)
		require.Equal(t, before, coalescingSnapshot(t, ch))
	}
	require.NotContains(t, logs.String(), "secret-canary")
}

func TestPrepareCoalescingChildNullRouting(t *testing.T) {
	for _, override := range []map[string]any{
		{"child": nil},
		{"child": map[string]any{"nested": map[string]any{"a": nil}}},
		{"child": map[string]any{"nested": nil}},
	} {
		makeChart := func() *chart.Chart {
			return coalescingNode("parent", map[string]any{
				"child": map[string]any{"nested": map[string]any{"a": "parent", "b": nil}},
			}, coalescingNode("child", map[string]any{
				"nested": map[string]any{"a": "child", "b": nil, "c": "child"},
			}))
		}
		got, err := PrepareCoalescing(makeChart(), override, CoalescingOptions{})
		require.NoError(t, err)
		want, err := chartutil.CoalesceValues(makeChart(), override)
		require.NoError(t, err)
		require.Equal(t, want, got.EffectiveValues)
	}
}

func TestPrepareCoalescingGlobalNullRouting(t *testing.T) {
	for _, tc := range []struct {
		parent any
		child  any
	}{
		{map[string]any{"a": nil}, map[string]any{"a": map[string]any{"default": true}}},
		{map[string]any{"a": map[string]any{"default": true}}, map[string]any{"a": nil}},
		{nil, nil}, {nil, "child"}, {"parent", nil},
	} {
		makeChart := func() *chart.Chart {
			return coalescingNode("parent", map[string]any{
				"global": map[string]any{"member": tc.parent},
			}, coalescingNode("child", nil))
		}
		values := map[string]any{"child": map[string]any{"global": map[string]any{
			"member": tc.child,
		}}}
		got, err := PrepareCoalescing(makeChart(), values, CoalescingOptions{})
		require.NoError(t, err)
		want, err := chartutil.CoalesceValues(makeChart(), values)
		require.NoError(t, err)
		require.Equal(t, want, got.EffectiveValues)
	}
	for _, reverse := range []bool{false, true} {
		parent, child := any(map[string]any{}), any(nil)
		if reverse {
			parent, child = child, parent
		}
		_, err := PrepareCoalescing(coalescingNode("parent", map[string]any{
			"global": map[string]any{"member": parent},
		}, coalescingNode("child", nil)), map[string]any{
			"child": map[string]any{"global": map[string]any{"member": child}},
		}, CoalescingOptions{})
		require.Error(t, err)
	}
}

func TestPrepareCoalescingAliasIsolation(t *testing.T) {
	ch := coalescingNode("parent", nil, coalescingNode("child", map[string]any{
		"outer": map[string]any{"credential": "chart-secret-canary"},
	}))
	ch.Metadata.Dependencies = []*chart.Dependency{
		{Name: "child", Version: "1.x", Alias: "one"},
		{Name: "child", Version: "1.x", Alias: "two"},
	}
	before := coalescingSnapshot(t, ch)
	values := map[string]any{
		"one": map[string]any{"outer": map[string]any{"credential": "first"}},
		"two": map[string]any{"outer": map[string]any{"credential": "second"}},
	}
	got, err := PrepareCoalescing(ch, values, CoalescingOptions{})
	require.NoError(t, err)
	require.Equal(t, chartutil.Values{
		"one": map[string]any{"global": map[string]any{},
			"outer": map[string]any{"credential": "first"}},
		"two": map[string]any{"global": map[string]any{},
			"outer": map[string]any{"credential": "second"}},
	}, got.EffectiveValues)
	want := got.EffectiveValues
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			parallel, err := PrepareCoalescing(ch, values, CoalescingOptions{})
			if err != nil {
				t.Error(err)
				return
			}
			require.Equal(t, want, parallel.EffectiveValues)
			parallel.Chart.Metadata.Dependencies[0].Alias = "independent"
		})
	}
	group.Wait()
	got.Chart.Metadata.Dependencies[0].Alias = "changed"
	got.Chart.Dependencies()[0].Values["outer"] = false
	require.Equal(t, before, coalescingSnapshot(t, ch))
	values["two"] = map[string]any{"outer": "override-secret-canary"}
	_, err = PrepareCoalescing(ch, values, CoalescingOptions{})
	require.Error(t, err)
	require.Equal(t, before, coalescingSnapshot(t, ch))
}

func TestPrepareCoalescingNestedAliasesRejectConflictBeforeInstall(t *testing.T) {
	logs := coalescingLogs(t)
	for _, override := range []any{"override-secret-canary", []any{"override-secret-canary"}} {
		ch, err := loader.Load("testdata/charts/coalescing-aliases")
		require.NoError(t, err)
		values := map[string]any{"two": map[string]any{"grand": map[string]any{
			"global": map[string]any{"a": map[string]any{"nested": override}},
		}}}
		before := coalescingSnapshot(t, ch)
		inputs, err := detachValues(values)
		require.NoError(t, err)
		prepared, err := PrepareCoalescing(ch, values, CoalescingOptions{})
		if err == nil {
			install := action.NewInstall(&action.Configuration{})
			install.ClientOnly, install.DryRun = true, true
			install.ReleaseName, install.Namespace = "application", "saved"
			_, actionErr := install.Run(prepared.Chart, prepared.Values)
			require.NoError(t, actionErr)
		}
		require.NotContains(t, logs.String(), "secret-canary")
		require.EqualError(t, err, "prepare Helm coalescing failed")
		require.Nil(t, prepared)
		require.Equal(t, before, coalescingSnapshot(t, ch))
		require.Equal(t, inputs, values)
	}
}

func TestPrepareCoalescingNestedAliasesMatchInstall(t *testing.T) {
	logs := coalescingLogs(t)
	for _, tc := range []struct {
		name   string
		values map[string]any
	}{
		{name: "defaults"},
		{name: "packaged grandchild", values: map[string]any{
			"two": map[string]any{"grand": map[string]any{
				"global": map[string]any{"a": map[string]any{
					"nested": map[string]any{"override": "kept"},
				}},
			}},
		}},
		{name: "unselected alias slot", values: map[string]any{
			"two": map[string]any{"sub": map[string]any{
				"global": map[string]any{"a": map[string]any{"nested": "unselected"}},
			}},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ch, err := loader.Load("testdata/charts/coalescing-aliases")
			require.NoError(t, err)
			before := coalescingSnapshot(t, ch)
			inputs, err := detachValues(tc.values)
			require.NoError(t, err)
			prepared, err := PrepareCoalescing(ch, tc.values, CoalescingOptions{})
			require.NoError(t, err)
			actual, err := loader.Load("testdata/charts/coalescing-aliases")
			require.NoError(t, err)
			require.NoError(t, chartutil.ProcessDependenciesWithMerge(actual, tc.values))
			want, err := chartutil.CoalesceValues(actual, tc.values)
			require.NoError(t, err)
			require.Equal(t, want, prepared.EffectiveValues)
			require.Equal(t, before, coalescingSnapshot(t, prepared.Chart))
			outcomes := make(chan struct {
				prepared *PreparedCoalescing
				err      error
			}, 4)
			for range 4 {
				go func() {
					parallel, err := PrepareCoalescing(ch, tc.values, CoalescingOptions{})
					outcomes <- struct {
						prepared *PreparedCoalescing
						err      error
					}{parallel, err}
				}()
			}
			for range 4 {
				outcome := <-outcomes
				require.NoError(t, outcome.err)
				require.Equal(t, want, outcome.prepared.EffectiveValues)
				require.Equal(t, before, coalescingSnapshot(t, outcome.prepared.Chart))
			}
			install := action.NewInstall(&action.Configuration{})
			install.ClientOnly, install.DryRun = true, true
			install.ReleaseName, install.Namespace = "application", "saved"
			result, err := install.Run(prepared.Chart, prepared.Values)
			require.NoError(t, err)
			var rendered map[string]any
			require.NoError(t, yaml.Unmarshal([]byte(result.Manifest), &rendered))
			encoded, err := json.Marshal(want)
			require.NoError(t, err)
			require.Equal(t, map[string]any{
				"apiVersion": "v1", "kind": "ConfigMap",
				"metadata": map[string]any{"name": "coalescing-aliases"},
				"data":     map[string]any{"values": string(encoded)},
			}, rendered)
			require.Equal(t, inputs, result.Config)
			require.Equal(t, inputs, tc.values)
			require.Equal(t, before, coalescingSnapshot(t, ch))
		})
	}
	require.NotContains(t, logs.String(), "secret-canary")
}

func TestPrepareCoalescingDetachedChartData(t *testing.T) {
	ch := coalescingChart(t)
	ch.Metadata.Dependencies = []*chart.Dependency{}
	ch.Metadata.Annotations = map[string]string{}
	ch.Metadata.Sources, ch.Metadata.Keywords = []string{}, []string{}
	ch.Metadata.Maintainers = []*chart.Maintainer{}
	got, err := PrepareCoalescing(ch, nil, CoalescingOptions{})
	require.NoError(t, err)
	require.Equal(t, ch.Metadata, got.Chart.Metadata)
	require.Equal(t, ch.Raw, got.Chart.Raw)
	require.Equal(t, ch.Templates, got.Chart.Templates)
	got.Chart.Raw[0].Data[0] = 'X'
	got.Chart.Templates[0].Data[0] = 'X'
	got.Chart.Metadata.Annotations["new"] = "detached"
	require.NotEqual(t, ch.Raw, got.Chart.Raw)
	require.NotEqual(t, ch.Templates, got.Chart.Templates)
	require.Empty(t, ch.Metadata.Annotations)
	ch.Metadata.Dependencies = []*chart.Dependency{{
		Name: "missing", Version: "*", Tags: []string{}, ImportValues: []any{
			map[string]string{"child": "ignored", "parent": "."},
		},
	}}
	got, err = PrepareCoalescing(ch, nil, CoalescingOptions{})
	require.NoError(t, err)
	require.Equal(t, ch.Metadata.Dependencies, got.Chart.Metadata.Dependencies)
	values, err := PrepareValues(ValuesOptions{Set: []SetValue{{
		Name: "from-set", Value: new("9223372036854775807"),
	}}})
	require.NoError(t, err)
	got, err = PrepareCoalescing(ch, values, CoalescingOptions{})
	require.NoError(t, err)
	require.Equal(t, map[string]any{"from-set": int64(9223372036854775807)}, got.Values)
}

func TestPrepareCoalescingImportPriority(t *testing.T) {
	makeChart := func() *chart.Chart {
		one := coalescingNode("one", map[string]any{"exports": map[string]any{
			"bundle":    map[string]any{"priority": "one", "first": true},
			"not-table": "chart-secret-canary",
		}})
		two := coalescingNode("two", map[string]any{"exports": map[string]any{
			"bundle": map[string]any{"priority": "two", "second": true},
		}})
		ch := coalescingNode("parent", map[string]any{"priority": "parent"}, one, two)
		ch.Metadata.Dependencies = []*chart.Dependency{
			{Name: "one", Version: "*", ImportValues: []any{
				"bundle", "not-table", "absent",
				map[string]any{"child": "exports.bundle", "parent": "nested.path"},
			}},
			{Name: "two", Version: "*", ImportValues: []any{
				"bundle", map[string]any{"child": "exports.bundle", "parent": "nested.path"},
			}},
		}
		return ch
	}
	logs := coalescingLogs(t)
	got, err := PrepareCoalescing(makeChart(), nil, CoalescingOptions{})
	require.NoError(t, err)
	actual := makeChart()
	require.NoError(t, chartutil.ProcessDependenciesWithMerge(actual, nil))
	want, err := chartutil.CoalesceValues(actual, nil)
	require.NoError(t, err)
	require.Equal(t, want, got.EffectiveValues)
	require.Equal(t, map[string]any{
		"path": map[string]any{"priority": "one", "first": true, "second": true},
	}, got.EffectiveValues["nested"])
	require.Equal(t, "parent", got.EffectiveValues["priority"])
	require.NotContains(t, logs.String(), "secret-canary")
}

func TestPrepareCoalescingDisabledImports(t *testing.T) {
	ch := coalescingNode("parent", map[string]any{"priority": "parent"},
		coalescingNode("child", map[string]any{"exports": map[string]any{
			"bundle": map[string]any{"priority": map[string]any{"credential": "chart-secret-canary"}},
		}}))
	ch.Metadata.Dependencies = []*chart.Dependency{{
		Name: "child", Version: "*", Condition: "enabled", ImportValues: []any{"bundle"},
	}}
	got, err := PrepareCoalescing(ch, map[string]any{"enabled": false}, CoalescingOptions{})
	require.NoError(t, err)
	require.Equal(t, chartutil.Values{"priority": "parent", "enabled": false}, got.EffectiveValues)
	got, err = PrepareCoalescing(ch, map[string]any{"enabled": true}, CoalescingOptions{})
	require.EqualError(t, err, "prepare Helm coalescing failed")
	require.Nil(t, got)
}

func TestGuardedTablesNullOperands(t *testing.T) {
	for _, merge := range []bool{false, true} {
		for _, tc := range []struct {
			destination map[string]any
			source      map[string]any
			want        map[string]any
		}{
			{nil, nil, nil},
			{nil, map[string]any{"a": nil}, map[string]any{"a": nil}},
			{map[string]any{"a": nil}, nil, map[string]any{"a": nil}},
			{map[string]any{"a": map[string]any{}}, map[string]any{"a": nil},
				map[string]any{"a": map[string]any{}}},
			{map[string]any{"a": nil}, map[string]any{"a": nil}, map[string]any{"a": nil}},
		} {
			got, err := guardedTables(tc.destination, tc.source, merge)
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		}
		got, err := guardedTables(map[string]any{"a": nil}, map[string]any{
			"a": map[string]any{"credential": "chart-secret-canary"},
		}, merge)
		require.NoError(t, err)
		want := map[string]any{}
		if merge {
			want["a"] = nil
		}
		require.Equal(t, want, got)
	}
}

func TestPrepareCoalescingRejectsUnsupportedGraphs(t *testing.T) {
	cycle := map[string]any{}
	cycle["secret-canary"] = cycle
	for _, values := range []map[string]any{cycle, {"secret-canary": make(chan int)}} {
		got, err := PrepareCoalescing(coalescingChart(t), values, CoalescingOptions{})
		require.EqualError(t, err, "prepare Helm coalescing failed")
		require.Nil(t, got)
	}
	ch := coalescingChart(t)
	ch.AddDependency(ch)
	got, err := PrepareCoalescing(ch, nil, CoalescingOptions{})
	require.EqualError(t, err, "prepare Helm coalescing failed")
	require.Nil(t, got)
}

func TestPrepareCoalescingGlobalAndImportConflicts(t *testing.T) {
	logs := coalescingLogs(t)
	for _, reverse := range []bool{false, true} {
		parent := map[string]any{"inner": map[string]any{"credential": "chart-secret-canary"}}
		child := map[string]any{"inner": "override-secret-canary"}
		if reverse {
			parent, child = child, parent
		}
		ch := coalescingNode("parent", map[string]any{"global": map[string]any{"a": parent}},
			coalescingNode("child", nil))
		got, err := PrepareCoalescing(ch, map[string]any{
			"child": map[string]any{"global": map[string]any{"a": child}},
		}, CoalescingOptions{})
		require.Error(t, err)
		require.Nil(t, got)
		for _, conflictParent := range []bool{false, true} {
			one := coalescingNode("one", map[string]any{"exports": map[string]any{"a": parent}})
			two := coalescingNode("two", map[string]any{"exports": map[string]any{"a": child}})
			ch := coalescingNode("parent", nil, one, two)
			ch.Metadata.Dependencies = []*chart.Dependency{
				{Name: "one", Version: "*", ImportValues: []any{"a"}},
				{Name: "two", Version: "*", ImportValues: []any{"a"}},
			}
			if conflictParent {
				ch.Values = child
				ch.Metadata.Dependencies = ch.Metadata.Dependencies[:1]
			}
			got, err := PrepareCoalescing(ch, nil, CoalescingOptions{})
			require.Error(t, err)
			require.Nil(t, got)
		}
	}
	require.NotContains(t, logs.String(), "secret-canary")
}

func TestPrepareCoalescingUpgradeModes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reset  bool
		reuse  bool
		values map[string]any
		want   map[string]any
	}{
		{"reset wins", true, true, map[string]any{"new": "override"},
			map[string]any{"new": "override", "default": "new"}},
		{"reuse", false, true, map[string]any{"new": "override"},
			map[string]any{"new": "override", "old": "config", "default": "old"}},
		{"implicit", false, false, map[string]any{},
			map[string]any{"old": "config", "default": "new"}},
		{"ignore old", false, false, map[string]any{"new": "override"},
			map[string]any{"new": "override", "default": "new"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := &release.Release{Chart: coalescingNode("old", map[string]any{
				"default": "old",
			}), Config: map[string]any{"old": "config"}}
			ch := coalescingNode("new", map[string]any{"default": "new"})
			got, err := PrepareCoalescing(ch, tc.values, CoalescingOptions{
				Current: current, ResetValues: tc.reset, ReuseValues: tc.reuse,
			})
			require.NoError(t, err)
			require.Equal(t, chartutil.Values(tc.want), got.EffectiveValues)
			require.Equal(t, tc.values, got.Values)
			require.Equal(t, ch.Values, got.Chart.Values)
		})
	}
	current := &release.Release{Chart: coalescingChart(t), Config: map[string]any{"outer": true}}
	for _, options := range []CoalescingOptions{
		{Current: current, ResetValues: true, ReuseValues: true},
		{Current: current},
	} {
		_, err := PrepareCoalescing(coalescingNode("new", nil),
			map[string]any{"unrelated": true}, options)
		require.NoError(t, err)
	}
	_, err := PrepareCoalescing(coalescingNode("new", nil), nil,
		CoalescingOptions{Current: current, ReuseValues: true})
	require.Error(t, err)
	current = &release.Release{Chart: coalescingNode("old", nil), Config: map[string]any{
		"outer": "chart-secret-canary",
	}}
	_, err = PrepareCoalescing(coalescingNode("new", nil), map[string]any{
		"outer": map[string]any{"credential": "override-secret-canary"},
	}, CoalescingOptions{Current: current, ReuseValues: true})
	require.Error(t, err)
}

func TestPrepareCoalescingLintAndIsolation(t *testing.T) {
	beforeEnv := os.Environ()
	beforeLogger := log.Writer()
	ch := coalescingChart(t)
	before := coalescingSnapshot(t, ch)
	_, err := PrepareCoalescing(ch, map[string]any{"outer": true}, CoalescingOptions{Lint: true})
	require.Error(t, err)
	values := map[string]any{"outer": map[string]any{"inner": map[string]any{"credential": nil}}}
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			got, err := PrepareCoalescing(ch, values, CoalescingOptions{Lint: true})
			if err != nil {
				t.Error(err)
				return
			}
			require.Equal(t, chartutil.Values{"outer": map[string]any{"inner": map[string]any{}}},
				got.EffectiveValues)
			got.Chart.Values["outer"] = false
		})
	}
	group.Wait()
	require.Equal(t, before, coalescingSnapshot(t, ch))
	require.Equal(t, beforeEnv, os.Environ())
	require.Equal(t, beforeLogger, log.Writer())
	require.Equal(t, map[string]any{"outer": map[string]any{
		"inner": map[string]any{"credential": nil},
	}}, values)
}

type coalescingDriver struct {
	driver.Driver
	history []*release.Release
	err     error
	trace   []string
}

func (d *coalescingDriver) Query(labels map[string]string) ([]*release.Release, error) {
	d.trace = append(d.trace, "query:"+labels["name"]+":"+labels["status"])
	return d.history, d.err
}

func (d *coalescingDriver) Create(key string, r *release.Release) error {
	d.trace = append(d.trace, "create:"+key)
	return d.err
}

func (d *coalescingDriver) Update(key string, r *release.Release) error {
	d.trace = append(d.trace, "update:"+key)
	return d.err
}

func (d *coalescingDriver) Delete(key string) (*release.Release, error) {
	d.trace = append(d.trace, "delete:"+key)
	return nil, d.err
}

func TestGuardUpgradeCoalescingSelectedHistory(t *testing.T) {
	logs := coalescingLogs(t)
	old := &release.Release{Name: "application", Version: 1,
		Info: &release.Info{Status: release.StatusDeployed}, Chart: coalescingChart(t),
		Config: map[string]any{"outer": "override-secret-canary"}}
	latest := &release.Release{Name: "application", Version: 2,
		Info: &release.Info{Status: release.StatusDeployed}, Chart: coalescingNode("old", nil)}
	backend := &coalescingDriver{Driver: driver.NewMemory(), history: []*release.Release{old, latest}}
	guard, err := GuardUpgradeCoalescing(backend, "application", coalescingNode("new", nil), nil,
		CoalescingOptions{ReuseValues: true})
	require.NoError(t, err)
	store := storage.Init(guard)
	got, err := store.History("application")
	require.NoError(t, err)
	require.Equal(t, []*release.Release{old, latest}, got)
	latest.Config = old.Config
	latest.Chart = old.Chart
	_, err = store.Last("application")
	require.Error(t, err)
	require.Equal(t, []string{"query:application:", "query:application:"}, backend.trace)
	require.NotContains(t, logs.String(), "secret-canary")
	latest.Info.Status = release.StatusPendingUpgrade
	require.NoError(t, guard.Create("application.v3", latest))
	_, err = store.History("application")
	require.NoError(t, err)
	sentinel := errors.New("backend unavailable")
	backend.err = sentinel
	require.ErrorIs(t, guard.Update("application.v3", latest), sentinel)
	_, err = guard.Delete("application.v3")
	require.ErrorIs(t, err, sentinel)
	_, err = store.History("application")
	require.ErrorIs(t, err, sentinel)
	require.Equal(t, []string{
		"query:application:", "query:application:", "create:application.v3",
		"query:application:", "update:application.v3", "delete:application.v3", "query:application:",
	}, backend.trace)
}

func TestGuardUpgradeCoalescingRealUpgrade(t *testing.T) {
	logs := coalescingLogs(t)
	current := &release.Release{Name: "application", Namespace: "saved", Version: 1,
		Info: &release.Info{Status: release.StatusDeployed}, Chart: coalescingChart(t)}
	backend := &coalescingDriver{Driver: driver.NewMemory(), history: []*release.Release{current}}
	options := CoalescingOptions{ReuseValues: true}
	desired := coalescingChart(t)
	_, err := PrepareCoalescing(desired, nil, CoalescingOptions{Current: current, ReuseValues: true})
	require.NoError(t, err)
	guard, err := GuardUpgradeCoalescing(backend, "application", desired, nil, options)
	require.NoError(t, err)
	current.Config = map[string]any{"outer": "override-secret-canary"}
	configuration := &action.Configuration{
		Releases: storage.Init(guard), Capabilities: chartutil.DefaultCapabilities.Copy(),
		KubeClient: &fake.PrintingKubeClient{Out: io.Discard},
		Log:        func(string, ...any) {},
	}
	upgrade := action.NewUpgrade(configuration)
	upgrade.ReuseValues = true
	got, err := upgrade.Run("application", desired, nil)
	require.EqualError(t, err, "prepare Helm coalescing failed")
	require.Nil(t, got)
	require.Equal(t, []string{"query:application:"}, backend.trace)
	require.NotContains(t, logs.String(), "secret-canary")
	current.Config = nil
	got, err = upgrade.Run("application", desired, nil)
	require.NoError(t, err)
	require.Equal(t, release.StatusDeployed, got.Info.Status)
	require.Equal(t, 2, got.Version)
	require.Equal(t, []string{
		"query:application:", "query:application:", "create:sh.helm.release.v1.application.v2",
		"update:sh.helm.release.v1.application.v1", "update:sh.helm.release.v1.application.v2",
	}, backend.trace)
}

func TestHistoryValuesFingerprint(t *testing.T) {
	logs := coalescingLogs(t)
	current := &release.Release{Name: "application", Namespace: "saved", Version: 1,
		Info: &release.Info{Status: release.StatusDeployed}, Chart: coalescingChart(t),
		Config: map[string]any{"outer": "override-secret-canary"}}
	raw, err := HistoryValuesFingerprint(current)
	require.NoError(t, err)
	require.Regexp(t, `^raw-history-v1:[a-f0-9]{64}$`, raw)
	current.Version = 9
	current.Info.Description = "volatile"
	current.Info.Status = release.StatusFailed
	encoded, err := json.Marshal(current)
	require.NoError(t, err)
	decoded := &release.Release{}
	require.NoError(t, json.Unmarshal(encoded, decoded))
	again, err := HistoryValuesFingerprint(decoded)
	require.NoError(t, err)
	require.Equal(t, raw, again)
	decoded.Config["changed"] = true
	changed, err := HistoryValuesFingerprint(decoded)
	require.NoError(t, err)
	require.NotEqual(t, raw, changed)
	current.Config = nil
	effective, err := HistoryValuesFingerprint(current)
	require.NoError(t, err)
	require.Regexp(t, `^effective-v1:[a-f0-9]{64}$`, effective)
	require.NotContains(t, logs.String(), "secret-canary")
	require.Equal(t, "application", current.Name)
	require.Equal(t, "saved", current.Namespace)
}

func TestHistoryValuesFingerprintStorageProjection(t *testing.T) {
	current := &release.Release{Chart: coalescingChart(t), Config: map[string]any{
		"large": int64(9223372036854775807), "a": "first", "z": "last",
	}}
	first, err := HistoryValuesFingerprint(current)
	require.NoError(t, err)
	data, err := json.Marshal(current)
	require.NoError(t, err)
	decoded := &release.Release{}
	require.NoError(t, json.Unmarshal(data, decoded))
	second, err := HistoryValuesFingerprint(decoded)
	require.NoError(t, err)
	require.Equal(t, first, second)
	decoded.Chart.Templates[0].Data = []byte("changed template")
	changed, err := HistoryValuesFingerprint(decoded)
	require.NoError(t, err)
	require.NotEqual(t, second, changed)
	current.Chart.Raw = []*chart.File{{Name: "omitted", Data: []byte("not persisted")}}
	current.Chart.AddDependency(coalescingNode("private", map[string]any{"omit": true}))
	private, err := HistoryValuesFingerprint(current)
	require.NoError(t, err)
	require.Equal(t, first, private)
}

func TestHistoryValuesFingerprintUnsupportedHistory(t *testing.T) {
	for _, ch := range []*chart.Chart{nil, {
		Metadata: &chart.Metadata{Name: "stored", Dependencies: []*chart.Dependency{nil}},
	}} {
		current := &release.Release{Chart: ch, Config: map[string]any{"a": true, "z": nil}}
		first, err := HistoryValuesFingerprint(current)
		require.NoError(t, err)
		require.Regexp(t, `^raw-history-v1:[a-f0-9]{64}$`, first)
		current.Config = map[string]any{"z": nil, "a": true}
		second, err := HistoryValuesFingerprint(current)
		require.NoError(t, err)
		require.Equal(t, first, second)
	}
	got, err := HistoryValuesFingerprint(&release.Release{Config: map[string]any{
		"secret-canary": make(chan int),
	}})
	require.EqualError(t, err, "encode Helm release history failed")
	require.Empty(t, got)
}

func coalescingLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })
	return &logs
}

func TestPrepareCoalescingRejectsProtectedConflicts(t *testing.T) {
	logs := coalescingLogs(t)
	for _, tc := range []struct {
		name     string
		defaults map[string]any
		values   map[string]any
	}{
		{"nested table", map[string]any{"inner": map[string]any{
			"credential": "chart-secret-canary",
		}}, map[string]any{"inner": "override-secret-canary"}},
		{"nested scalar", map[string]any{"inner": "chart-secret-canary"},
			map[string]any{"inner": map[string]any{"credential": "override-secret-canary"}}},
		{"nested list", map[string]any{"inner": []any{"chart-secret-canary"}},
			map[string]any{"inner": map[string]any{"credential": "override-secret-canary"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ch := coalescingChart(t)
			ch.Values = map[string]any{"outer": tc.defaults}
			got, err := PrepareCoalescing(ch, map[string]any{"outer": tc.values}, CoalescingOptions{})
			require.EqualError(t, err, "prepare Helm coalescing failed")
			require.Nil(t, got)
			require.NotContains(t, logs.String(), "secret-canary")
		})
	}
	for _, defaults := range []any{"chart-secret-canary", []any{"chart-secret-canary"}} {
		for _, reverse := range []bool{false, true} {
			ch := coalescingChart(t)
			ch.Values = map[string]any{"outer": defaults}
			values := map[string]any{"outer": map[string]any{"credential": "override-secret-canary"}}
			if reverse {
				ch.Values, values = values, ch.Values
			}
			got, err := PrepareCoalescing(ch, values, CoalescingOptions{})
			require.EqualError(t, err, "prepare Helm coalescing failed")
			require.Nil(t, got)
		}
	}
	require.NotContains(t, logs.String(), "secret-canary")
}

func TestPrepareCoalescingNulls(t *testing.T) {
	for _, tc := range []struct {
		name     string
		defaults map[string]any
		values   map[string]any
		want     map[string]any
	}{
		{"root null", map[string]any{"a": map[string]any{"x": true}},
			map[string]any{"a": nil}, map[string]any{}},
		{"nested null", map[string]any{"a": map[string]any{"x": true, "y": nil}},
			map[string]any{"a": map[string]any{"x": nil, "z": nil}},
			map[string]any{"a": map[string]any{"y": nil, "z": nil}}},
		{"default null", map[string]any{"a": nil},
			map[string]any{"a": map[string]any{}}, map[string]any{"a": map[string]any{}}},
		{"both null", map[string]any{"a": nil}, map[string]any{"a": nil}, map[string]any{}},
		{"absent nil", nil, map[string]any{"a": nil}, map[string]any{"a": nil}},
		{"absent defaults", map[string]any{"a": nil, "b": map[string]any{}}, nil,
			map[string]any{"a": nil, "b": map[string]any{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ch := coalescingChart(t)
			ch.Values = tc.defaults
			got, err := PrepareCoalescing(ch, tc.values, CoalescingOptions{})
			require.NoError(t, err)
			require.Equal(t, chartutil.Values(tc.want), got.EffectiveValues)
			require.Equal(t, tc.defaults, ch.Values)
			require.Equal(t, tc.values, got.Values)
		})
	}
}
