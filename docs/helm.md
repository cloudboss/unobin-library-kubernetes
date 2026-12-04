# Helm configuration

Import `github.com/cloudboss/unobin-library-kubernetes//helm` for Helm. This
library provides configuration and client setup. It has no registered resources,
data sources, or actions yet.

The optional `kubernetes` field uses the same configuration as the Kubernetes
libraries. One factory input can configure both:

```ub
factory: {
  inputs: {
    kubernetes: {
      type:    library-config('github.com/cloudboss/unobin-library-kubernetes//config/kubernetes')
      default: {}
    }
  }
  imports: {
    core: 'github.com/cloudboss/unobin-library-kubernetes//api/core/v1'
    helm: 'github.com/cloudboss/unobin-library-kubernetes//helm'
  }
  library-configs: {
    core: input.kubernetes
    helm: {
      kubernetes:             input.kubernetes
      helm-driver:            'secret'
      repository-config-path: './helm/repositories.yaml'
      repository-cache:       './_output/helm/repository'
      registry-config-path:   './helm/registry.json'
    }
  }
}
```

For an input that includes all Helm settings, use
`library-config('github.com/cloudboss/unobin-library-kubernetes//config/helm')`.
All fields are optional. `helm: {}` uses standard Kubernetes loading and Helm
defaults. Relative paths are relative to the running factory's working directory.

| Field | Default source |
| --- | --- |
| `kubernetes` | Client-go loading, including `KUBECONFIG` and in-cluster credentials |
| `helm-driver` | `HELM_DRIVER`, then `secret` |
| `namespace` | `HELM_NAMESPACE`, then the selected Kubernetes namespace |
| `debug` | `HELM_DEBUG`, then `false` |
| `plugins-path` | `HELM_PLUGINS`, then Helm's data directory |
| `registry-config-path` | `HELM_REGISTRY_CONFIG`, then Helm's registry credential file |
| `repository-config-path` | `HELM_REPOSITORY_CONFIG`, then Helm's repository configuration file |
| `repository-cache` | `HELM_REPOSITORY_CACHE`, then Helm's repository cache directory |
| `burst-limit` | `HELM_BURST_LIMIT`, then `100` |
| `qps` | `HELM_QPS`, then `0` (client-go default) |

Explicit settings override the environment, including `debug: false` and client
limits set to zero. Burst must be between zero and 2147483647. QPS must be finite,
nonnegative, and fit a 32-bit floating point value. Helm's standard environment
parsing applies when settings are omitted.

Namespace selection uses an operation's explicit namespace first, then the Helm
`namespace` setting, then `HELM_NAMESPACE`, then client-go's namespace selection.
An explicit empty Helm `namespace` skips `HELM_NAMESPACE` and uses the Kubernetes
namespace. Configuration for one alias does not change another alias.

Kubernetes authentication, context, TLS, proxy, and impersonation settings use
the shared client-go loader. Helm-specific `HELM_KUBE*` and Terraform-specific
`KUBE_*` overrides do not replace that configuration. Inline certificates use
base64 data; certificate paths stay file paths. Nested token, client key data,
and exec environment values retain their sensitivity and nonpersistent support.

Only `secret` and `configmap` storage are supported. Other driver values from
configuration or `HELM_DRIVER` are rejected. Registry authentication uses the
standard Helm credential file and credential helpers; configuration does not
perform registry logins or write credentials. Terraform's `registries` blocks
and `experiments.manifest` setting are not supported. Debug settings do not
enable Helm action logs containing chart values or credentials.
