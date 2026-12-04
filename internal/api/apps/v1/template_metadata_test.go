package v1

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	jsonpatch "gopkg.in/evanphx/json-patch.v4"

	config "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
)

func templateMetadataAPI(t *testing.T, object any, timestamp bool) *config.Configuration {
	t.Helper()
	encoded, err := json.Marshal(object)
	require.NoError(t, err)
	var document map[string]any
	require.NoError(t, json.Unmarshal(encoded, &document))
	template := document["spec"].(map[string]any)["template"].(map[string]any)
	if timestamp {
		template["metadata"].(map[string]any)["creationTimestamp"] = nil
	}
	stored, err := json.Marshal(document)
	require.NoError(t, err)
	return testAPI(t, func(w http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodPatch {
			body, err := io.ReadAll(request.Body)
			require.NoError(t, err)
			patch, err := jsonpatch.DecodePatch(body)
			require.NoError(t, err)
			after, err := patch.Apply(stored)
			if err != nil {
				t.Logf("server rejected patch: %v", err)
				apiError(t, w, http.StatusUnprocessableEntity)
				return
			}
			stored = after
		}
		_, err := w.Write(stored)
		require.NoError(t, err)
	})
}

func TestRolloutRestartTemplateTimestampEncoding(t *testing.T) {
	for _, kind := range []string{"Deployment", "DaemonSet", "StatefulSet"} {
		for _, timestamp := range []bool{false, true} {
			name := "omitted"
			if timestamp {
				name = "null"
			}
			t.Run(kind+"/"+name, func(t *testing.T) {
				c := templateMetadataAPI(t, restartWorkload(kind, true), timestamp)
				output, err := restartAction(kind).Run(t.Context(), c)
				require.NoError(t, err)
				require.Equal(t, restartTime, output.RestartAt)
			})
		}
	}
}

func TestWorkloadUpdateTemplateTimestampEncoding(t *testing.T) {
	for _, kind := range []string{"deployment", "daemon-set", "stateful-set"} {
		for _, timestamp := range []bool{false, true} {
			name := "omitted"
			if timestamp {
				name = "null"
			}
			t.Run(kind+"/"+name, func(t *testing.T) {
				fixture := rolloutAnnotationWorkload(t, kind, nil)
				*fixture.containers = new([]Container{{Name: "app", Image: new("nginx:updated")}})
				c := templateMetadataAPI(t, fixture.object, timestamp)
				require.NoError(t, fixture.update(c))
			})
		}
	}
}
