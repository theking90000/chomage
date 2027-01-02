# Repository and Package

A cluster-scoped Repository names an OCI registry path. Each cluster-scoped Package selects one chart by its OCI manifest digest and optional Helm values. `chomage operator add` resolves a tag once over HTTPS using local Docker credentials when available. The official chart defaults to `main`. Git records the resolved digest, so moving a tag cannot change the deployment.

```yaml
apiVersion: packages.chomage.dev/v1
kind: Repository
metadata:
  name: official
spec:
  url: oci://ghcr.io/theking90000/chomage/charts
---
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: chomage-operator
spec:
  repositoryRef:
    name: official
  chart: operator
  digest: sha256:1111111111111111111111111111111111111111111111111111111111111111
  values:
    identity:
      credential: prod-operator
```

Replace the example digest with the chart digest from the workflow summary. To migrate an existing Package, replace `spec.version` with `spec.digest` using the output of `oras resolve ghcr.io/theking90000/chomage/charts/operator:<tag>`. Use the chart manifest digest, distinct from the container image digest.

## Operator settings

For an operator created by `chomage init` in cluster `prod`, the identity credential is typically `prod-operator`. Use the actual Credential name from your repository.

| Field under `spec.values` | Default | Effect |
| --- | --- | --- |
| `identity.credential` | Empty | Select a Credential containing the operator age private key. Without it, the operator cannot decrypt shared credentials. |
| `image` | Published image | Override the operator image. |
| `resources` | Requests 50m CPU and 96Mi memory | Set Kubernetes resource requests and limits. |

During a rolling upgrade the old operator stays running until its replacement
is ready. Allow room for one extra Pod with the new requests. Explicit
`spec.values.resources.requests` entries take precedence over the chart defaults.

The operator has Kubernetes `cluster-admin` and Talos `os:admin` even without an age key. Restrict access to `chomage-system`. Anyone who can create Talos ServiceAccounts there, read their Secrets or mount them in a pod can gain full Talos access. Use only trusted charts, repositories and declarations.

Before upgrading an existing cluster, run the updated **chomage-k8s** to enable Talos API access on the control planes. Confirm that the Talos ServiceAccount API and the talos Service in default are available before upgrading the operator. Talos issues and rotates the operator's client certificate automatically.

## Registry names

Chomage publishes charts and locally built images under `ghcr.io/theking90000/chomage/`.
The Package selects the chart. The published chart pins its container image.

| Application | Helm chart | Container image |
| --- | --- | --- |
| Operator | `charts/operator` | `images/operator` |
| [Git Editor](../../applications/git-editor.md) | `charts/git-editor` | `images/git-editor` |
| [Single sign-on](../../applications/sso/README.md) | `charts/sso` | `images/sso` |
| [Backup Scheduler](../../applications/backup-scheduler/README.md) | `charts/backup-scheduler` | `images/backup-scheduler` |
| [Node Exporter](../../applications/node-exporter.md) | `charts/node-exporter` | Upstream `quay.io/prometheus/node-exporter` |
| [kube-state-metrics](../../applications/kube-state-metrics.md) | `charts/kube-state-metrics` | Upstream `registry.k8s.io/kube-state-metrics/kube-state-metrics` |
| [Metrics Server](../../applications/metrics-server.md) | `charts/metrics-server` | Upstream `registry.k8s.io/metrics-server/metrics-server` |
| [Metrics](../../applications/metrics.md) | `charts/metrics` | Upstream `quay.io/prometheus/prometheus` |
| [Grafana](../../applications/grafana/README.md) | `charts/grafana` | Upstream `grafana/grafana` and `kiwigrid/k8s-sidecar` |

## Private registries

Use one of these optional Repository fields for OCI chart pulls. Omit both for public charts.

- `spec.secretRef.name` selects an existing Kubernetes pull Secret in `chomage-system`.
- `spec.credentialRef.name` selects a Chomage Credential whose decrypted bytes contain a Docker config JSON document with an `auths` entry for the registry. Chomage requests a shared, repository-owned pull Secret. The operator populates and rotates its `.dockerconfigjson` key.

```yaml
apiVersion: packages.chomage.dev/v1
kind: Repository
metadata:
  name: internal
spec:
  url: oci://registry.example.org/charts
  credentialRef:
    name: registry-login
```

Flux reads the referenced Secret to fetch charts. Configure workload image pull credentials separately. Changing or removing the Credential reference withdraws the generated Secret. Externally supplied Secrets stay under their original owner's control.

## Flux

Commit the declarations alongside your cluster configuration. Run `chomage-k8s` against that commit. It provisions Flux, publishes the declarations to Kubernetes and checks progress while Flux installs the charts. To have the operator sync a Git branch, create a [GitSync](../git.chomage.dev/git-sync.md) in the cluster. Packages reconcile independently, with no dependency ordering.

Each Package owns an OCIRepository and HelmRelease of the same name in `chomage-system`. Flux retrieves the chart and handles install, upgrades and drift correction. The workstation and operator both maintain this mapping. Check the observed generation, readiness and message in Package status. Inspect the two Flux objects for detailed conditions.

Change `spec.digest` for an upgrade, including an upgrade of the operator itself. Change `repositoryRef.name` to switch one package to a mirror, or the Repository URL to redirect all its consumers. The workstation updates declarations it published. Keep their Git and cluster specs consistent.

To uninstall a Package managed by GitSync, remove its declaration from the tracked branch. Flux prunes the Package, Kubernetes collects its OCIRepository and HelmRelease, and Flux uninstalls the release. This also applies to `chomage-operator`. Keep Flux running through cleanup.

For a Package published only by the workstation, remove its declaration and delete the live Package through the Kubernetes API.

## Annotated Secrets

A chart can request named [Credentials](../credentials.chomage.dev/credential.md) for individual Secret keys. For example, the operator chart creates a Secret like this when configured with the values above.

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: chomage-operator-identity
  namespace: chomage-system
  annotations:
    credentials.chomage.dev/identity: prod-operator
type: Opaque
```

Leave requested keys out of chart data. Each annotation suffix selects a Secret key and the annotation value names an encrypted Credential. Keep plaintext out of Helm values. Anyone able to create annotated Secrets can request decryptable credentials.

The workstation unlocks its local identities, resolves the operator Credential to one age private key and writes the Secret while Helm waits for the Pod. The operator reopens the mounted file on each pass. It can repair or rotate requested keys using Credentials available in its own cluster inventory. Supply encrypted Credential declarations there for autonomous reconciliation. The workstation also publishes the Credential named by a GitSync. Other shared Credentials need a separate path into the cluster. A missing reference is reported. An unmatched identity leaves existing data intact. If both environments can decrypt a given name, keep their plaintext identical.

Removing an annotation releases that key without erasing it. Disabling the operator identity removes the chart-managed Secret and mount. Keep the workstation identity available for recovery.

## Migration

To move an existing installation, keep its Package name. Create a Repository
pointing to `oci://ghcr.io/theking90000/chomage/charts` and update
`repositoryRef.name`, `chart` and `digest` together. Change `chomage-operator`
to `operator` or `chomage-git-editor` to `git-editor` in `spec.chart`.
Resolve the new chart digest before committing. A chart name change can
cause Flux to uninstall and reinstall the release. Plan for interruption and
keep the old Repository until all its consumers have moved.

Replace legacy Operator declarations with the two resources above. Retire the old self-managing Deployment before switching controllers. The new installer does not adopt or delete existing legacy resources. Retain recovery credentials before retiring the old Secret.

[API definitions](../../../packages/chart/crds/packages.yaml)

## Repository field reference

`packages.chomage.dev/v1` · Cluster scope · `repositories`

Paths below are relative to `spec`. Required fields inside optional objects apply when the object is present.

| Field | Type | Presence and constraints |
| --- | --- | --- |
| `secretRef` | object | Optional |
| `secretRef.name` | string | Required · min length `1` |
| `credentialRef` | object | Optional |
| `credentialRef.name` | string | Required · min length `1` |
| `url` | string | Required · pattern `^oci://[a-z0-9.-]+(:[0-9]+)?(/[a-z0-9._-]+)*/?$` |

## Package field reference

`packages.chomage.dev/v1` · Cluster scope · `packages`

Paths below are relative to `spec`. Required fields inside optional objects apply when the object is present.

| Field | Type | Presence and constraints |
| --- | --- | --- |
| `repositoryRef` | object | Required |
| `repositoryRef.name` | string | Required · min length `1` |
| `chart` | string | Required · pattern `^[a-z0-9][a-z0-9._-]*$` |
| `digest` | string | Required · pattern `^sha256:[a-f0-9]{64}$` |
| `values` | object | Optional |

Reported fields under `status`.

| Field | Type | Constraints |
| --- | --- | --- |
| `observedGeneration` | integer | format `int64` |
| `ready` | boolean | — |
| `message` | string | — |
