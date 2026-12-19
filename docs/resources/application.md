# Application

An `Application` selects a package, an exact version and optional values. Ordinary packages correspond to one Helm chart. The [platform package](#reserved-application) selects two charts with separate permissions. Once the cluster is bootstrapped, pushing an ordinary Application to `main` is enough to deploy it.

```yaml
apiVersion: chomage.dev/v1
kind: Application
metadata:
  name: welcome
spec:
  package: http
  version: 1.0.0
  values:
    message: Hello from Git
```

| Field | Ordinary application |
|---|---|
| `metadata.name` | Name of the Application, HelmRelease and Helm release. Use at most 48 characters, unique across both application kinds. |
| `spec.package` | Chart name in the chart source selected by the [Cluster](README.md#cluster). The chart must already be published. |
| `spec.version` | Exact chart version. An image can change independently of this version. |
| `spec.values` | Optional map passed to the chart. The chart defines which values it uses. If present, `values.machine` must name an active [Machine](machine.md). |

## What changes when you edit a value?

The [Application controller](../../applications/operator/application.go) derives a HelmRelease with the same name in the workload namespace, normally `chomage-apps`. It copies the package, version and values. The platform supplies the chart source and the restricted `chomage-release` service account.

| Change in Git | Effect |
|---|---|
| Edit `spec.values.message` on `welcome` | The [HTTP chart](../../applications/http/) updates a ConfigMap. The kubelet refreshes the mounted file asynchronously. The Pod template stays the same. |
| Edit `spec.values.image.digest` on a chart that uses it in the Pod template | Helm renders the same chart with a new image. The Deployment creates a new ReplicaSet. The chart's rollout strategy determines when the old Pods stop. |
| Change `spec.version` | Flux resolves the selected chart version and Helm renders it with the declared values. |
| Remove the Application | Flux prunes the Application. Kubernetes garbage collection removes its owned HelmRelease and Flux handles the Helm uninstall. Renaming creates a new identity. |

The controller watches **both** Applications and HelmReleases. If someone edits an owned release directly, the next comparison restores its desired spec. If the release disappears, the controller recreates it. A same-name release owned by someone else produces `ReleaseNameConflict`.

## Reading status

Look at `status.conditions` on the Application. A current `Ready=True` means the controller saw a ready HelmRelease for the desired spec. Compare the condition's `observedGeneration` with `metadata.generation` to avoid reading the result of an earlier edit. HelmRelease conditions explain installation and upgrade failures.

A successful Git sync only confirms that Kubernetes accepted the declaration. See [which controller acts next](../gitops.md#ownership).

## Reserved Application

`chomage init` places this document after the Cluster in `cluster.yaml`, separated by `---`. It can live in any resource file.

```yaml
apiVersion: chomage.dev/v1
kind: Application
metadata:
  name: chomage
spec:
  package: chomage
  version: 1.3.0
  digest: sha256:6ee0181bbce6bd520e7034a8e3d076ca7f680ddbe121f8de6b83b266f0fd182a
```

The version identifies the published release for readers. **The digest selects the bytes.** Update both fields together. Changing the version alone never moves the pin. The CLI checks the version format without consulting a tag or a built-in release catalog. The [defaults](../../configuration/intent/platform.go) only seed new instances.

The [Registry](registry.md) supplies the address. Flux fetches `<registry>/releases/chomage` by digest. The [bundle](../../applications/chomage/release/) contains two OCIRepositories pinned to chart digests and two HelmReleases. The operator image digest is part of the bundle. This Application accepts no component values.

| HelmRelease | Installer authority |
|---|---|
| `chomage-crds/chomage-crds` | Install Chomage API definitions |
| `chomage-system/chomage-operator` | Deploy the controllers after the CRD release is ready |

## Updating Chomage

Bootstrap seeds the source directly from the checkout. The platform Kustomization owns both chart sources and both HelmReleases. Only Flux writes their specifications.

| `Cluster.spec.operator.selfUpdate` | Who updates the existing bundle digest |
|---|---|
| `false` (default) | Run `chomage` after pushing. Bootstrap revokes any previous delegation before patching the source. |
| `true` | Run `chomage` once to grant access. The controller then reads the live Application and patches only `spec.ref.digest` on `chomage-system/chomage-platform`. Bootstrap observes this field while delegated. |

The Git pin is trusted. Review it like executable code. A release can change the platform within its installer permissions. The registry URL, service accounts and admission policy remain under bootstrap control. There is no automatic version selection.

`SourceReconciled` means the source selects the desired digest. `BootstrapManaged` means the operator cannot patch the source. Check the [platform Kustomization and releases](../gitops.md#operator) for rollout health. To recover a broken controller, commit a known good pin with self-update disabled and run `chomage`.

The reserved Application owns no ordinary release. The controller removes a stale same-name workload HelmRelease only after checking its controller reference, UID and installer. Deleting the platform Application leaves the protected releases in place and blocks bootstrap.

The [operator chart](../../applications/operator/chart/templates/deployment.yaml) runs the Application and Network controllers as separate Deployments. They share an image and have different service accounts. Each has one replica. Its default rolling update permits one extra Pod and zero unavailable Pods. When the Pod template changes, Kubernetes normally keeps the old Pod while the new image downloads. The new Pod needs spare capacity. Without a readiness probe, Kubernetes can consider it ready before its watches have synchronized.
