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
| `spec.values` | Optional map passed to the chart. The chart defines which values it uses. If present, `values.machine` must be a string naming a declared [Machine](machine.md). A standalone Machine qualifies. The chart decides how to use it. |

## What changes when you edit a value?

The [Application controller](../../applications/chomage/operator/application.go) derives a HelmRelease with the same name in the workload namespace, normally `chomage-apps`. It copies the package, version and values. The platform supplies the chart source and the restricted `chomage-release` service account.

| Change in Git | Effect |
|---|---|
| Edit `spec.values.message` on `welcome` | The [HTTP chart](../../applications/catalog/http/) updates a ConfigMap. The kubelet refreshes the mounted file asynchronously. The Pod template stays the same. |
| Edit `spec.values.image.digest` on a chart that uses it in the Pod template | Helm renders the same chart with a new image. The Deployment creates a new ReplicaSet. The chart's rollout strategy determines when the old Pods stop. |
| Change `spec.version` | Flux resolves the selected chart version and Helm renders it with the declared values. |
| Remove the Application | Flux prunes the Application. Kubernetes garbage collection removes its owned HelmRelease and Flux handles the Helm uninstall. Renaming creates a new identity. |

For example, `values: {machine: beacon}` requires `Machine/beacon` in the same workload namespace. The controller watches referenced Machines and retries when they change. An invalid reference (`InvalidMachineReference`), missing or terminating Machine, invalid address or read failure blocks creation and updates. The last owned release stays intact. A Machine reference alone does not schedule a Pod.

The controller also watches Applications and HelmReleases. If someone edits an owned release directly, the next comparison restores its desired spec. If the release disappears, the controller recreates it. A same-name release owned by someone else produces `ReleaseNameConflict`.

## Reading status

Look at `status.conditions` on the Application. A current `Ready=True` means the controller saw a matching HelmRelease with both `status.observedGeneration` and the Ready condition at the current generation. Active Reconciling or Stalled conditions prevent success. On the Application itself, compare both observed generations with `metadata.generation` to avoid reading the result of an earlier edit. HelmRelease conditions explain installation and upgrade failures.

An unavailable HelmRelease read produces `Unknown / ReleaseReadFailed`. A timeout or lost write response produces `Unknown / ReleaseWriteUnconfirmed`. The next attempt reads the release again before making any change. An explicit admission or authorization rejection produces `False / ReleaseRejected`.

A successful Git sync only confirms that Kubernetes accepted the declaration. See [which controller acts next](../gitops.md#ownership).

## Reserved Application

A valid instance can omit this document until installation. [Registry setup](../gitops.md#registry) proposes the first private release alongside the Cluster when possible. For anonymous pulls, declare the exact published version and top-level manifest digest yourself. The document can live in any resource file. For example

```yaml
apiVersion: chomage.dev/v1
kind: Application
metadata:
  name: chomage
spec:
  package: chomage
  version: 1.4.0
  digest: sha256:3123b628d1f74f01a8a5306c4846697a80f6c099d8cf80ddc0aae7dca5ec989c
```

The version identifies the published release for readers. **The digest selects the bytes.** Update both fields together. Changing the version alone never moves the pin. Offline validation checks the declaration and references without consulting the registry. A subsequent registry edit preserves the existing pin.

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
| `true` | Run `chomage` to grant access after Flux applies the revision. The operator checks the live Cluster and Application and can patch only `spec.ref.digest` on `chomage-system/chomage-platform`. Bootstrap observes this field while delegated. |

The Git pin is trusted. Review it like executable code. A release can change the platform within its installer permissions. The registry URL, service accounts and admission policy remain under bootstrap control. Updates require an explicit Git edit.

The operator requires one active Cluster and the platform Application owned by the instance sync. Flux marks that Kustomization as reconciling before applying the objects. The operator reads both declarations directly between two reads of the same completed Kustomization revision and resource version. A partial apply, failed sync or concurrent change blocks the patch. This covers either order when one commit disables self-update and changes the digest. The patch also tests the source UID and resource version. A fresh read must confirm the new pin.

These checks depend on Flux publishing progress before applying the declarations. Kubernetes has no transaction across the declarations, sync, RBAC and source. A previously authorized request can still finish after a later sync starts. For a strict handoff, or when upgrading an older operator, first disable self-update without changing the pin, run `chomage` and verify revocation. Then change the pin and run `chomage` again. Install updated controller read permissions with the matching CLI before relying on new watches.

`BootstrapManaged` means the declaration leaves selection to bootstrap. `AwaitingDelegation` indicates missing effective permissions. `WaitingForGit` means the controller could not establish a stable sync. `SourceReconciled` confirms digest selection only. Check [rollout health](../gitops.md#operator) separately or follow [explicit recovery](../recovery.md#recover-platform-delivery).

The reserved Application owns no ordinary release. The controller removes a stale same-name workload HelmRelease only after checking its controller reference, UID and installer. Deleting the platform Application leaves the protected releases in place and blocks bootstrap.

The [operator chart](../../applications/chomage/operator/chart/templates/deployment.yaml) runs the Application and Network controllers as separate Deployments. They share an image and have different service accounts. Each has one replica. Its default rolling update permits one extra Pod and zero unavailable Pods. Kubernetes normally keeps the old Pod while its replacement downloads the image and synchronizes its watches. The new Pod needs spare capacity.

On port 8081, `/livez` checks that the process responds and `/readyz` checks that every required watch cache has synchronized. An unhealthy Application does not block the controller that can repair it. Each Pod serves controller-runtime reconciliation metrics at `127.0.0.1:8080/metrics` on its own loopback interface.
