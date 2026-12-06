package helm

import (
	"net/url"
	"regexp"
	"slices"
	"strings"

	"sigs.k8s.io/yaml"

	config "github.com/cloudboss/unobin-library-kubernetes/config/helm"
)

var urlUserinfoPattern = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^/\s@]+)@`)

type operationError struct {
	message string
	cause   error
}

func (e *operationError) Error() string { return e.message }
func (e *operationError) Unwrap() error { return e.cause }

func redactError(operation string, cause error, secrets ...string) error {
	if cause == nil {
		return nil
	}
	detail := sanitizeErrorText(cause.Error(), secrets...)
	if detail == "" {
		return &operationError{message: operation + " failed", cause: cause}
	}
	return &operationError{message: operation + ": " + detail, cause: cause}
}

func sanitizeErrorText(text string, secrets ...string) string {
	sanitized := urlUserinfoPattern.ReplaceAllString(text, "${1}[REDACTED]@")
	seen := make(map[string]struct{}, len(secrets))
	candidates := make([]string, 0, len(secrets))
	addCandidate := func(value string) {
		if value == "" {
			return
		}
		if _, exists := seen[value]; exists {
			return
		}
		seen[value] = struct{}{}
		candidates = append(candidates, value)
	}
	for _, secret := range secrets {
		addCandidate(secret)
		addCandidate(url.QueryEscape(secret))
		addCandidate(url.PathEscape(secret))
	}
	slices.SortFunc(candidates, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	for _, candidate := range candidates {
		sanitized = strings.ReplaceAll(sanitized, candidate, "[REDACTED]")
	}
	return sanitized
}

func clientSecrets(c *config.Configuration) []string {
	if c == nil || c.Kubernetes == nil {
		return nil
	}
	var secrets []string
	if c.Kubernetes.Token != nil && *c.Kubernetes.Token != "" {
		secrets = append(secrets, *c.Kubernetes.Token)
	}
	if c.Kubernetes.ClientKeyData != nil && *c.Kubernetes.ClientKeyData != "" {
		secrets = append(secrets, *c.Kubernetes.ClientKeyData)
	}
	if c.Kubernetes.Exec != nil && c.Kubernetes.Exec.Env != nil {
		for _, env := range *c.Kubernetes.Exec.Env {
			if env.Value != "" {
				secrets = append(secrets, env.Value)
			}
		}
	}
	return secrets
}

func chartSecrets(options ChartOptions) []string {
	var secrets []string
	if options.RepositoryPassword != nil && *options.RepositoryPassword != "" {
		secrets = append(secrets, *options.RepositoryPassword)
	}
	for _, raw := range []string{options.Chart, deref(options.Repository)} {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.User == nil {
			continue
		}
		if password, ok := parsed.User.Password(); ok && password != "" {
			secrets = append(secrets, password)
		}
	}
	return secrets
}

func valuesSecrets(options ValuesOptions) []string {
	var docs []string
	for _, value := range options.Values {
		if value != nil && *value != "" {
			docs = append(docs, *value)
		}
	}
	return appendSecrets(
		yamlValuesSecrets(docs...),
		sensitiveSetValues(options.SetSensitive, options.SetWO),
	)
}

func yamlValuesSecrets(docs ...string) []string {
	var secrets []string
	for _, doc := range docs {
		if doc == "" {
			continue
		}
		var parsed any
		if err := yaml.Unmarshal([]byte(doc), &parsed); err != nil {
			continue
		}
		collectStringLeaves(parsed, &secrets)
	}
	return secrets
}

func collectStringLeaves(value any, out *[]string) {
	switch typed := value.(type) {
	case string:
		if len(typed) >= 4 {
			*out = append(*out, typed)
		}
	case map[string]any:
		for _, child := range typed {
			collectStringLeaves(child, out)
		}
	case []any:
		for _, child := range typed {
			collectStringLeaves(child, out)
		}
	}
}

func sensitiveSetValues(groups ...[]SensitiveSetValue) []string {
	var secrets []string
	for _, group := range groups {
		for _, item := range group {
			if item.Value != "" {
				secrets = append(secrets, item.Value)
			}
		}
	}
	return secrets
}

func appendSecrets(groups ...[]string) []string {
	var combined []string
	for _, group := range groups {
		combined = append(combined, group...)
	}
	return combined
}
