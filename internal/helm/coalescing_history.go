package helm

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/releaseutil"
	"helm.sh/helm/v3/pkg/storage/driver"
)

type coalescingUpgradeDriver struct {
	driver.Driver
	name    string
	chart   *chart.Chart
	values  map[string]any
	options CoalescingOptions
	mutated bool
}

func GuardUpgradeCoalescing(
	backend driver.Driver, name string, ch *chart.Chart, values map[string]any,
	options CoalescingOptions,
) (driver.Driver, error) {
	detached, err := detachChart(ch)
	if err != nil {
		return nil, protectedError("prepare Helm upgrade coalescing", err)
	}
	inputs, err := detachValues(values)
	if err != nil {
		return nil, protectedError("prepare Helm upgrade coalescing", err)
	}
	options.Current = nil
	return &coalescingUpgradeDriver{
		Driver: backend, name: name, chart: detached, values: inputs, options: options,
	}, nil
}

func (d *coalescingUpgradeDriver) Query(labels map[string]string) ([]*release.Release, error) {
	history, err := d.Driver.Query(labels)
	if err != nil {
		return history, err
	}
	if d.mutated || labels["name"] != d.name || labels["owner"] != "helm" ||
		labels["status"] != "" || len(history) == 0 {
		return history, nil
	}
	sorted := append([]*release.Release(nil), history...)
	for _, item := range sorted {
		if item == nil || item.Info == nil {
			return nil, protectedError("prepare Helm upgrade history", errors.New("invalid history"))
		}
	}
	releaseutil.Reverse(sorted, releaseutil.SortByRevision)
	current := sorted[0]
	if current.Info.Status != release.StatusDeployed {
		return nil, errors.New("latest Helm release must be deployed before upgrade")
	}
	options := d.options
	options.Current = current
	if _, err := PrepareCoalescing(d.chart, d.values, options); err != nil {
		return nil, err
	}
	return history, nil
}

func (d *coalescingUpgradeDriver) Create(key string, r *release.Release) error {
	d.mutated = true
	return d.Driver.Create(key, r)
}

func (d *coalescingUpgradeDriver) Update(key string, r *release.Release) error {
	d.mutated = true
	return d.Driver.Update(key, r)
}

func (d *coalescingUpgradeDriver) Delete(key string) (*release.Release, error) {
	d.mutated = true
	return d.Driver.Delete(key)
}

func HistoryValuesFingerprint(current *release.Release) (string, error) {
	if current == nil {
		return "", errors.New("missing Helm release history")
	}
	// Storage omits private dependency links and Raw chart files.
	type projectionModel struct {
		Chart  *chart.Chart
		Config map[string]any
	}
	projection, err := json.Marshal(projectionModel{current.Chart, current.Config})
	if err != nil {
		return "", protectedError("encode Helm release history", err)
	}
	var stored projectionModel
	if err := json.Unmarshal(projection, &stored); err != nil {
		return "", protectedError("decode Helm release history", err)
	}
	projection, err = json.Marshal(stored)
	if err != nil {
		return "", protectedError("encode stored Helm release history", err)
	}
	tag, contents := "raw-history-v1:", projection
	if stored.Chart != nil && stored.Chart.Metadata != nil {
		if detached, err := detachChart(stored.Chart); err == nil {
			if effective, err := guardedChartValues(detached, stored.Config, false); err == nil {
				tag = "effective-v1:"
				contents, err = json.Marshal(struct {
					Chart     *chart.Chart
					Effective map[string]any
				}{stored.Chart, effective.AsMap()})
				if err != nil {
					return "", protectedError("encode Helm effective history", err)
				}
			}
		}
	}
	digest := sha256.Sum256(contents)
	return tag + hex.EncodeToString(digest[:]), nil
}
