package helm

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	config "github.com/cloudboss/unobin-library-kubernetes/config/helm"
	kubernetes "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
)

func TestRedactErrorPreservesCauseAndScrubsSecrets(t *testing.T) {
	cause := errors.New(
		`GET https://user:top-secret@charts.example/index.yaml: 401 Unauthorized (token="bearer-val")`,
	)
	err := redactError("acquire Helm chart", cause, "bearer-val", "top-secret")
	require.Error(t, err)
	require.ErrorIs(t, err, cause)
	require.Contains(t, err.Error(), "acquire Helm chart:")
	require.Contains(t, err.Error(), "401 Unauthorized")
	require.Contains(t, err.Error(), "https://[REDACTED]@charts.example/index.yaml")
	require.NotContains(t, err.Error(), "top-secret")
	require.NotContains(t, err.Error(), "bearer-val")
}

func TestClientSecretsExtractsCredentials(t *testing.T) {
	c := &config.Configuration{
		Kubernetes: &kubernetes.Configuration{
			Token:         new("token-secret"),
			ClientKeyData: new("key-secret"),
			Exec: &kubernetes.Exec{
				Env: &[]kubernetes.ExecEnv{{Name: "AUTH", Value: "exec-secret"}},
			},
		},
	}
	secrets := clientSecrets(c)
	require.ElementsMatch(t, []string{"token-secret", "key-secret", "exec-secret"}, secrets)
}
