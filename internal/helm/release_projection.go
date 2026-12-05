package helm

import (
	"encoding/json"
	"fmt"
	"strings"

	"helm.sh/helm/v3/pkg/release"
)

func (r *ReleaseResource) output(
	current *release.Release, server, backend string,
) (*ReleaseResourceOutput, error) {
	if current == nil || current.Info == nil || current.Chart == nil || current.Chart.Metadata == nil {
		return nil, fmt.Errorf("missing successful Helm release result")
	}
	if current.Info.Status != release.StatusDeployed {
		return nil, fmt.Errorf("helm operation did not return a deployed release")
	}
	fingerprint, err := HistoryValuesFingerprint(current)
	if err != nil {
		return nil, err
	}
	cloaked, err := detachValues(current.Config)
	if err != nil {
		return nil, protectedError("prepare Helm release metadata values", err)
	}
	if cloaked == nil {
		cloaked = map[string]any{}
	}
	for _, entry := range deref(r.SetSensitive) {
		if deref(entry.Type) == "literal" {
			cloaked[entry.Name] = "(sensitive value)"
		} else {
			err := applySet(cloaked, entry.Name, "(sensitive value)", new("string"), false)
			if err != nil {
				return nil, protectedError("cloak Helm release metadata values", err)
			}
		}
	}
	encoded, err := json.Marshal(cloaked)
	if err != nil {
		return nil, protectedError("encode Helm release metadata values", err)
	}
	metadata := current.Chart.Metadata
	version := metadata.Version
	if configured := strings.TrimSpace(deref(r.Version)); configured != "" &&
		strings.TrimPrefix(configured, "v") == strings.TrimPrefix(version, "v") {
		version = configured
	}
	return &ReleaseResourceOutput{
		Server: server, Namespace: current.Namespace, Name: current.Name, HelmDriver: backend,
		ID: current.Name, Version: version, Status: string(current.Info.Status),
		HistoryFingerprint: fingerprint,
		Metadata: ReleaseMetadata{
			Name: current.Name, Namespace: current.Namespace, Chart: metadata.Name,
			Version: metadata.Version, AppVersion: metadata.AppVersion, Revision: int64(current.Version),
			FirstDeployed: current.Info.FirstDeployed.Unix(),
			LastDeployed:  current.Info.LastDeployed.Unix(),
			Notes:         current.Info.Notes, Values: string(encoded),
		},
	}, nil
}
