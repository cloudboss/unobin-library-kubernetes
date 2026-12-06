# Helm

Import `github.com/cloudboss/unobin-library-kubernetes//helm` for Helm. This
library provides the `release` resource and the `template` data source. Helm and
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
| `registry-config-path` | `HELM_REGISTRY_CONFIG`, then Helm's registry credential file |
| `repository-config-path` | `HELM_REPOSITORY_CONFIG`, then Helm's repository configuration file |
| `repository-cache` | `HELM_REPOSITORY_CACHE`, then Helm's repository cache directory |
| `burst-limit` | `HELM_BURST_LIMIT`, then `100` |
| `qps` | `HELM_QPS`, then `0` (client-go default) |

Explicit settings override the environment, including client limits set to zero.
Burst must be between zero and 2147483647. QPS must be finite, nonnegative, and
fit a 32-bit floating point value. Helm's standard environment parsing applies
when settings are omitted.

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
and `experiments.manifest` setting are not supported.

Chart acquisition and dependency updates support local files, HTTP(S), and OCI.
Third-party downloader plugins are not executed. Use `plain-http` for plain HTTP
OCI registries and `insecure-skip-tls-verify` to skip TLS verification on chart
repositories and OCI registries.

## Releases

The `release` resource requires `chart` and `name`. It installs an application
chart, upgrades it when managed inputs or stored Helm content change, and
uninstalls it on destroy. Names use Helm syntax and contain 1–53 characters.
The same local, archive, HTTP(S), repository, and OCI sources described below
apply. `version` accepts an exact chart version (with an optional leading `v`)
or a SemVer range constraint.

```ub
factory: {
  imports: { helm: 'github.com/cloudboss/unobin-library-kubernetes//helm' }
  library-configs: { helm: {} }
  resources: {
    application: helm.release {
      chart: './charts/application'
      name: 'application'
      namespace: 'default'
      values: ['replicas: 2']
    }
  }
}
```

Operations finish synchronously. `wait` defaults to true, `wait-for-jobs` to
false, and `timeout` to 300 seconds (must be at least 1). `disable-webhooks`
disables Helm hooks. Install supports `create-namespace`, `skip-crds`,
`render-subchart-notes` (true by default), and `take-ownership`. Upgrade also
supports `force-update`, `reset-values`, `recreate-pods`, and `max-history`
(zero or greater; zero means unlimited). `description` is used when another
change requires an operation; it does not cause an upgrade by itself.
`postrender` accepts `binary-path` and ordered `args`. An empty binary path
disables post-rendering.

Uninstall respects Helm's `helm.sh/resource-policy: keep` annotation. Kept objects
remain after release history is deleted. Informational text about kept objects
does not make a successful uninstall fail.

`reset-values` defaults to false. With no desired overrides, Helm can retain the
previous release Config. Removing all overrides does not guarantee that old
values are cleared; use `reset-values: true` when that is required. Nonempty
overrides follow ordinary Helm upgrade behavior. `reuse-values` and `lint` are
not supported in this release. Normal rendering and chart values-schema checks
still run through Helm.

The resource saves the actual server, namespace, name, and storage driver.
Refresh and destroy use that address with current credentials. Explicit edits
to `name`, `namespace`, or the configuration fields `helm-driver`, `namespace`,
`kubernetes.server`, `kubernetes.kubeconfig`, `kubernetes.current-context`, and
`kubernetes.namespace` replace the release, even when the resolved address is
equal. Changes to environment variables or kubeconfig file contents alone do
not retarget an existing release.

The published SDK also compares optional configuration object presence. Adding
or removing `kubernetes`, including an empty or credentials-only object, can
replace the release. Token changes within an existing object do not replace it
when addressing and managed history are unchanged. An omitted object and an
explicit null retain the SDK's ordinary null behavior.

Drift detection compares stored chart content and effective values in Helm
history. An external Helm upgrade or rollback can require an update. Direct
changes to chart-created Kubernetes objects are outside this comparison.
Revision, timestamps, notes, and other informational metadata alone do not cause
updates. Metadata describes the last successful managed operation. Refresh
accepts current history observations under Unobin's normal refresh behavior.
A saved NoOp plan uses its planned observation; make a new plan to detect later
external changes.

Errors preserve underlying causes while redacting repository passwords, URL
credentials, Kubernetes tokens and keys, and sensitive values. Post-renderer
execution errors omit stderr and rendered manifest contents. Operations return
without automatic retries, rollback, cleanup, or release adoption. Failed,
pending, and other non-deployed history requires manual resolution before plan
or upgrade; destroy can uninstall non-pending releases (including failed
releases) while blocking pending in-flight operations. A failed install can
leave history and objects outside Unobin state; inspect and resolve them before
retrying. `atomic`, `cleanup-on-fail`, `replace`, `upgrade-install`, Terraform
`timeouts`, and import are unsupported. Uninstall uses Helm's keep-resource
policy and does not promise namespace or CRD deletion.

Release `set-sensitive`, YAML values, and repository passwords persist as
sensitive inputs. Metadata cloaks `set-sensitive` paths; metadata and history
comparison outputs are sensitive. `set-wo` and `set-wo-revision` are unsupported,
and `set-sensitive` does not provide write-only storage. No manifest or live
resource map is exported.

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

`set`, `set-sensitive` (both `release` and `template`), and `set-wo` support
override modes: `auto` and `string` for all three, plus `literal` for `set` and
`set-sensitive`. Auto mode uses Helm's value parser for dotted paths, indexed
lists, booleans, numbers, and null. String mode keeps scalar values as strings.
Literal mode parses YAML at the exact top-level name, so a dotted name remains
one key. `set-list` uses Helm's comma-list grammar; escape commas when they are
part of a value.

Map/non-map conflicts with chart defaults, dependency values, or global values
are rejected before rendering because Helm warnings can include their contents. Null deletions remain supported. This check runs after
the ordinary ordered YAML and set overrides have been merged.

Sensitive values remain in Unobin plans and state. Protect those files and
configure state encryption.
