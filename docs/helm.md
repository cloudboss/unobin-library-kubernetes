# Helm

Import `github.com/cloudboss/unobin-library-kubernetes//helm` for Helm. This
library provides the `template` data source for chart rendering. Helm and
Kubernetes client code is compiled into the factory; the `helm` and `kubectl`
executables are not required.

## Configuration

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
| `namespace` | `HELM_NAMESPACE`, then the Kubernetes context's namespace |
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

The namespace comes from an operation's explicit namespace first, then the Helm
`namespace` setting, then `HELM_NAMESPACE`, then client-go.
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

Chart acquisition and dependency updates support local files, HTTP(S), and OCI.
Third-party downloader plugins are not executed; `plugins-path` does not enable
them.

## Template rendering

The `template` data source requires `chart` and `name`. A chart can be a local
directory or archive, a direct URL, an HTTP repository chart, or an OCI chart.
Set `repository` and `version` when the chart reference needs them. Repository
credentials and TLS files apply to chart acquisition. Helm's configured registry
credential file also applies to OCI charts.

Rendering is local by default and does not require a reachable cluster. Set
`validate: true` to use Helm's discovery and existing-object ownership checks
against the configured cluster. Validation reads the cluster; rendering never
installs releases, creates namespaces, or runs hooks. Kubernetes `lookup` calls in charts
retain client-only dry-run behavior.
A cluster can defer schema checks until an object is submitted, so rendering
does not guarantee full Kubernetes schema validation.

Results include `manifest`, the grouped `manifests` map, raw `crds`, and `notes`.
Use `include-crds` to add CRDs to the manifest bundle. `disable-webhooks` excludes
Helm hooks from that bundle, and `skip-tests` excludes test hooks. `show-only`
filters template paths with glob patterns; every nonempty pattern must match.
Repeated or overlapping patterns repeat matching documents. A post-renderer
can process the regular manifest stream through `postrender.binary-path` and its
ordered `args`.

Rendered `manifest`, `manifests`, and `notes` outputs are sensitive because charts
can render Secret objects and other credential material. The `crds` output contains
raw chart definitions and is ordinary public output. Inputs that can contain secret
values remain sensitive.
The template's `set-wo` field follows the source data source's final override
step. It is persisted and does not provide write-only storage.

## Chart values

`values` accepts ordered YAML mappings. Later mappings override earlier values,
merging nested maps and replacing scalars and lists. `set`, `set-list`, and
`set-sensitive` overrides apply after YAML values, in that order. Entries within
each list apply in declaration order.

`set` supports `auto`, `string`, and `literal` types. Auto mode uses Helm's value
parser for dotted paths, indexed lists, booleans, numbers, and null. String mode
keeps scalar values as strings. Literal mode parses YAML at the exact top-level
name, so a dotted name remains one key. `set-list` uses Helm's comma-list grammar;
escape commas when they are part of a value.

Map/non-map conflicts with chart defaults, dependency values, or global values
are rejected before rendering because Helm warnings can include their contents. Null deletions remain supported. This check runs after
the ordinary ordered YAML and set overrides have been merged.

Sensitive values remain in Unobin plans and state. Protect those files and
configure state encryption.
