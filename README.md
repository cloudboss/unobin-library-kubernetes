# unobin-library-kubernetes

Kubernetes libraries for [Unobin](https://github.com/cloudboss/unobin).

Read the [full documentation](https://cloudboss.co/docs/unobin-library-kubernetes/).

The shared Kubernetes configuration is available at
`github.com/cloudboss/unobin-library-kubernetes//config/kubernetes`.

The Go module is `github.com/cloudboss/unobin-library-kubernetes`.

The [Helm library](docs/helm.md) at `//helm` manages releases with `release` and
renders charts with the `template`
data source. Its configuration nests the shared Kubernetes settings under `kubernetes`.

See [Architecture](docs/architecture.md) for public package ownership and API
group/version boundaries.

## Configuration

Configuration uses client-go's loading rules: `KUBECONFIG` is a list of files
to merge, and `~/.kube/config` is the default when that variable is unset.
When configuration is empty, client-go tries the in-cluster service account.
Kubeconfig authentication includes client certificates, bearer tokens,
token files, OIDC, and exec credential plugins.

The library configuration fields override the selected kubeconfig context:

| Fields | Meaning |
| --- | --- |
| `kubeconfig` | Load one explicit file instead of the default search. |
| `current-context`, `namespace` | Select the context and default namespace. |
| `server`, `tls-server-name` | API server URL and TLS certificate name. |
| `certificate-authority`, `certificate-authority-data` | CA certificate path or base64 PEM. |
| `insecure-skip-tls-verify`, `disable-compression` | TLS verification and response compression options. |
| `proxy-url` | HTTP, HTTPS, or SOCKS5 proxy URL. Otherwise use client-go's proxy environment handling. |
| `client-certificate`, `client-certificate-data` | Client certificate path or base64 PEM. |
| `client-key`, `client-key-data` | Client private key path or base64 PEM. |
| `token`, `token-file` | Bearer token value or token file path. |
| `exec` | Exec credential plugin configuration. |
| `as`, `as-uid`, `as-groups`, `as-user-extra` | Kubernetes impersonation options. |

All fields are optional. File paths inside kubeconfig are relative to that file;
paths set directly in the library configuration are relative to the process's
working directory. Use one file or data field for each certificate or key.
The `*-data` fields accept base64-encoded PEM, as kubeconfig does.

The `exec` object uses `command`, `args`, `env`, `api-version`,
`interactive-mode`, `provide-cluster-info`, and `install-hint`. Each `env` item
has `name` and `value` fields. For `client.authentication.k8s.io/v1`, set
`interactive-mode` explicitly. Client-go runs the helper and manages credential
refresh. Helpers and their environment must be available where the factory runs.

An explicit credential replaces inherited user credentials. The `token` field can
reference an action output through an ordinary Unobin expression. A token value
is a snapshot; use an exec helper or token file when refresh is required.

Tokens, private key data, and exec environment values are marked sensitive. Treat
plans and state as sensitive too, and configure Unobin state encryption.

## Typed API constructs

| Import | Resources | Data sources | Actions |
| --- | --- | --- | --- |
| `//api/core/v1` | `config-map`, `config-map-data`, `default-service-account`, `endpoints`, `limit-range`, `namespace`, `node-taint`, `persistent-volume`, `persistent-volume-claim`, `pod`, `replication-controller`, `resource-quota`, `secret`, `secret-data`, `service`, `service-account` | `config-map`, `endpoints`, `namespace`, `namespaces`, `node`, `nodes`, `persistent-volume`, `persistent-volume-claim`, `pod`, `secret`, `server-version`, `service`, `service-account` | `cordon-node`, `drain-node`, `uncordon-node` |
| `//api/apps/v1` | `daemon-set`, `deployment`, `stateful-set` | `daemon-set`, `deployment`, `stateful-set` | `rollout-restart`, `rollout-status`, `scale` |
| `//api/batch/v1` | `cron-job`, `job` | `cron-job`, `job` | `run-cron-job` |
| `//api/networking/v1` | `ingress`, `ingress-class`, `network-policy` | `ingress`, `ingress-class`, `network-policy` | — |
| `//api/rbac/v1` | `cluster-role`, `cluster-role-binding`, `role`, `role-binding` | `cluster-role`, `cluster-role-binding`, `role`, `role-binding` | — |
| `//api/storage/v1` | `csi-driver`, `storage-class` | `storage-class` | — |
| `//api/autoscaling/v1` | `horizontal-pod-autoscaler` | — | — |
| `//api/autoscaling/v2` | `horizontal-pod-autoscaler` | — | — |
| `//api/policy/v1` | `pod-disruption-budget` | — | `evict-pod` |
| `//api/coordination/v1` | `lease` | — | — |
| `//api/discovery/v1` | `endpoint-slice` | `endpoint-slice` | — |
| `//api/scheduling/v1` | `priority-class` | — | — |
| `//api/node/v1` | `runtime-class` | — | — |
| `//api/certificates/v1` | `certificate-signing-request` | — | — |
| `//api/authentication/v1` | `token-request` | — | — |
| `//api/authorization/v1` | — | `self-subject-access-review` | — |
| `//api/admissionregistration/v1` | `mutating-webhook-configuration`, `validating-webhook-configuration`, `validating-admission-policy`, `validating-admission-policy-binding` | `mutating-webhook-configuration` | — |
| `//api/apiregistration/v1` | `api-service` | — | — |
| `//api/apiextensions/v1` | `custom-resource-definition` | `custom-resource-definition` | — |

All import paths share the module prefix `github.com/cloudboss/unobin-library-kubernetes`.

Typed resources use Kubernetes API operations with resource-specific update and
replacement behavior. Most typed resource metadata requires exactly one of `name`
or `generate-name`. Embedded workload template metadata can omit both, but cannot
set both. Namespaced resources default to `default`; set metadata namespace to
use another namespace.
Reads and deletion use the saved server and object identity with current
credentials. Resource outputs exclude volatile server metadata. Service outputs
include current load-balancer ingress endpoints; changes to those endpoints
refresh outputs without mutating the Service.

```ub
factory: {
  imports: {
    core: 'github.com/cloudboss/unobin-library-kubernetes//api/core/v1'
  }
  library-configs: { core: {} }
  resources: {
    settings: core.config-map {
      object: {
        metadata: { name: 'settings' }
        data: { greeting: 'hello' }
      }
    }
  }
  outputs: {
    name: { value: resource.settings.object.metadata.name }
  }
}
```

ConfigMap `binary-data` values use standard base64. With `immutable: true`,
changing text or binary data, or disabling immutability, replaces the ConfigMap.

Secret `object` inputs and outputs are sensitive ordinary state values. Text
`data` is computed when omitted and cleared by an explicit empty map. Selected
`binary-data` values use standard base64. Payload updates replace the complete
remote data map; immutable payload changes replace the Secret. Creation waits
for a service account token by default when the returned Secret has that type.
Metadata changes remain updates. Deletion returns when the API accepts the
request; finalizers can delay actual removal.

Deployment takes `metadata` and `spec` inputs, including a typed pod template.
It waits for rollout after create and update unless `wait-for-rollout` is false.
`create-timeout`, `update-timeout`, and `delete-timeout` accept positive Go
durations and default to `10m`. Deletion waits for the saved object to disappear.
Selector and other immutable-field changes require replacement; normal container
and replica changes update the existing Deployment.

## Typed API data sources

Import `github.com/cloudboss/unobin-library-kubernetes//api/core/v1` for these
read-only lookups:

| Data source | Result |
| --- | --- |
| `config-map` | Live metadata, string data, base64 binary data, and immutable flag. |
| `namespace` | Live metadata and ordered namespace finalizers. |
| `service` | Live metadata, service specification, and status. |

Set `metadata.name` to select an object. ConfigMap and Service lookups default
`metadata.namespace` to `default`. Namespace lookup is cluster-scoped. Metadata
labels and annotations are not query selectors. Data sources use the current
library configuration and return unfiltered live values.

A missing ConfigMap returns empty data maps and its configured immutable value,
or false. A missing Namespace returns a null `spec`; a missing Service returns
null `spec` and `status`. These results describe absence without owning or
creating the requested object.

## Dynamic objects

Import `github.com/cloudboss/unobin-library-kubernetes//dynamic` to manage built-in
or custom Kubernetes objects:

```ub
factory: {
  imports: {
    kubernetes: 'github.com/cloudboss/unobin-library-kubernetes//dynamic'
  }
  library-configs: { kubernetes: {} }
  resources: {
    settings: kubernetes.object {
      manifest: {
        apiVersion: 'v1'
        kind: 'ConfigMap'
        metadata: { name: 'settings' }
        data: { greeting: 'hello' }
      }
    }
  }
  outputs: {
    name: { value: resource.settings.name }
  }
}
```

`manifest` accepts one structured object with `apiVersion`, `kind`, and
`metadata.name`. It is an open object with typed `apiVersion`, `kind`,
`metadata.name`, and optional `metadata.namespace` fields. Other fields retain
their native Kubernetes names and values. Manifest inputs and outputs are not
sensitive. Use the typed `secret` construct in `//api/core/v1` for secrets.
JSON and YAML strings, lists, scalars, and null are rejected. Server-side apply
requires an explicit name; `metadata.generateName` is not supported. Namespaced
objects use `metadata.namespace`, or the configured namespace when it is absent.
Cluster-scoped objects must omit the namespace.
CRDs must be established and discoverable before their custom objects are applied.

The resource uses server-side apply. `field-manager` defaults to `unobin`, and
`force-conflicts` defaults to `false`. Apply can adopt an existing object; conflicts
with another manager fail unless `force-conflicts` is enabled. Fields omitted
from an updated manifest follow Kubernetes field-ownership rules.

Changes to the API version, kind, name, namespace, or field manager require
replacement. Changes to explicit `server`, `kubeconfig`, `current-context`, or
configuration `namespace` also require replacement. Prior objects retain their
saved server and namespace for reads and deletion; current credentials are used.
Updates and deletes enforce the saved UID to protect a new object with the same
name. Deletion waits for the original object to disappear, including finalizers;
`delete-timeout` defaults to `2m` and accepts a positive Go duration such as `30s`.

Outputs include `server`, `api-version`, `kind`, `name`, `namespace`, and `uid`.
The `fields` and `values` outputs store the applied field selection and
its observed values for drift detection. Resource versions, timestamps, status,
and other managers' fields are excluded. The saved selection also detects changes
when another manager takes ownership of a field.

The `dynamic` library also provides `annotations`, `env`, and `labels`
server-side apply resources, the `api-resources`, `manifest`, `object`, and
`objects` data sources, and the `wait` action.

The `dynamic.object` and `dynamic.objects` data sources return the same open
object contract. Declared fields can be read, for example
`data-source.settings.object?.metadata.name`. Arbitrary fields such as `spec`
are preserved but cannot be read through this contract. These outputs are
not sensitive.

For external JSON or YAML, pass the decoded value through `dynamic.manifest`.
It converts an opaque value to the open manifest contract without contacting
Kubernetes. Its input and output are not sensitive.

```ub
data-sources: {
  document: kubernetes.manifest {
    value: @core.from-yaml(input.manifest-yaml)
  }
}
resources: {
  settings: kubernetes.object {
    manifest: data-source.document.manifest
  }
}
```

Use `@core.from-json` for JSON. For multiple YAML documents, convert
`@core.from-yaml-all` to a map and use one converter and resource per document:

```ub
data-sources: {
  documents: kubernetes.manifest {
    @for-each: {
      for i, value in @core.from-yaml-all(input.manifests-yaml): @core.to-string(i) => value
    }
    value: @each.value
  }
}
resources: {
  objects: kubernetes.object {
    @for-each: data-source.documents
    manifest: @each.value.manifest
  }
}
```

Factories that pass structured objects directly keep the same syntax. Resource
schema version 2 still reads saved structured inputs and migrates saved JSON or
YAML manifest strings without changing saved outputs. Rebuild factories and
regenerate saved plans after upgrading.

## Development

Run the development targets with Docker and Make:

```sh
make deps
make build
make test
make vet
make lint
```

The targets use pinned Go and golangci-lint images. Containers run with the
current user's UID and GID, and keep their caches in `_output/`.

Run `make docs` to generate the reference manual from library schemas and Go
documentation comments. It uses the Cloudboss MkDocs theme. Generated files
under `docs/reference/` are excluded from Git.

Successful dependency downloads and builds create `_output/.deps` and
`_output/.build`. Make skips these commands while their inputs are unchanged.
Module changes trigger dependency downloads; project file changes trigger a
build. Tests, vet, and lint run each time they are requested.

Run `make test-integration-kind` for a temporary Kubernetes cluster or
`make test-integration-live` for an explicitly selected cluster. See
[Integration tests](tests/integration/README.md) for configuration and scenarios.

See [AGENTS.md](AGENTS.md) for repository conventions and [LICENSE](LICENSE) for
the MIT license.
