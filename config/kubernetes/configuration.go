package kubernetes

import (
	"github.com/cloudboss/unobin/pkg/runtime"
	"github.com/cloudboss/unobin/pkg/sdk/cfg"
)

// Configuration defines Kubernetes cluster connection and authentication settings.
type Configuration struct {
	// Kubeconfig sets an explicit kubeconfig file path.
	Kubeconfig *string
	// CurrentContext names the kubeconfig context to use.
	CurrentContext *string
	// Namespace sets the default Kubernetes namespace.
	Namespace *string
	// Server sets the Kubernetes API server URL.
	Server *string
	// TLSServerName overrides the server name used for TLS verification.
	TLSServerName *string
	// InsecureSkipTLSVerify disables TLS certificate verification when true.
	InsecureSkipTLSVerify *bool
	// CertificateAuthority sets the path to a PEM certificate authority file.
	CertificateAuthority *string
	// CertificateAuthorityData sets base64-encoded PEM certificate authority data.
	CertificateAuthorityData *string
	// ProxyURL sets an HTTP, HTTPS, or SOCKS5 proxy URL for API requests.
	ProxyURL *string
	// DisableCompression disables gzip response compression when true.
	DisableCompression *bool
	// ClientCertificate sets the path to a PEM client certificate file.
	ClientCertificate *string
	// ClientCertificateData sets base64-encoded PEM client certificate data.
	ClientCertificateData *string
	// ClientKey sets the path to a PEM client private key file.
	ClientKey *string
	// ClientKeyData sets base64-encoded PEM client private key data.
	ClientKeyData *string `ub:",sensitive,allow-nonpersistent"`
	// Token sets a bearer token for API authentication.
	Token *string `ub:",sensitive,allow-nonpersistent"`
	// TokenFile sets the path to a file containing a bearer token.
	TokenFile *string
	// Exec configures standard client-go credential commands. They run synchronously
	// and do not inherit Kubernetes request contexts; operation timeouts do not
	// interrupt them. Credential commands must terminate independently.
	Exec *Exec
	// As sets the username to impersonate for API requests.
	As *string
	// AsUID sets the user UID to impersonate for API requests.
	AsUID *string
	// AsGroups sets the groups to impersonate for API requests.
	AsGroups *[]string
	// AsUserExtra sets extra impersonation attributes for API requests.
	AsUserExtra *map[string][]string
}

// Exec configures a client-go exec credential plugin.
type Exec struct {
	// Command sets the credential plugin executable name or path.
	Command string
	// APIVersion sets the client authentication API version expected by the plugin.
	APIVersion string
	// Args sets command-line arguments passed to the credential plugin.
	Args *[]string
	// Env sets additional environment variables for the credential plugin.
	Env *[]ExecEnv
	// InteractiveMode controls terminal usage for the credential plugin.
	InteractiveMode *string
	// ProvideClusterInfo passes cluster metadata to the credential plugin when true.
	ProvideClusterInfo *bool
	// InstallHint sets a help message shown when the plugin binary is missing.
	InstallHint *string
}

// ExecEnv sets one environment variable for a credential plugin.
type ExecEnv struct {
	// Name sets the environment variable name.
	Name string
	// Value sets the sensitive environment variable value.
	Value string `ub:",sensitive,allow-nonpersistent"`
}

func Library() *runtime.Library {
	return &runtime.Library{
		Name:        "kubernetes-config",
		Description: "Kubernetes configuration for Unobin.",
		Compatibility: runtime.LibraryCompatibility{
			RequiredAPI:            "1.2",
			SuggestedUnobinVersion: "v0.15.0-a.11",
		},
		Configuration: LibraryConfiguration(),
	}
}

func LibraryConfiguration() *cfg.ConfigurationType[*Configuration] {
	return &cfg.ConfigurationType[*Configuration]{
		Description: "Kubernetes client configuration",
		New:         func() *Configuration { return &Configuration{} },
	}
}
