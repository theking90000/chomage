# Application

An `Application` selects a Helm chart, an exact version and the values for one named installation. Once the cluster is bootstrapped, pushing an ordinary Application to `main` is enough to deploy it.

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

| Field | Meaning |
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

`chomage init` declares the controller itself using the same resource format. The name `chomage-operator` and package `operator` are reserved. Its only supported value is `spec.values.image.digest`. The [Registry](registry.md) supplies the image repository.

Bootstrap owns the chart, repository, accounts and permissions. Every run of `chomage` reconciles the image digest committed in Git, even when the operator is unavailable. The built-in image digest only seeds `init`. Before rolling out the operator or granting self-update, bootstrap waits for Flux to fetch **and apply** the selected Git revision.

By default, changing the image requires running `chomage` after pushing. To let the running operator also apply image changes automatically, set this field on the existing Cluster.

```yaml
spec:
  operator:
    selfUpdate: true
```

Run `chomage` to grant access. Bootstrap checks the admission policy before granting the operator permission to patch only `spec.values.image.digest` on `chomage-system/chomage-operator`. Setting `selfUpdate: false` and running `chomage` revokes that permission without changing the declared digest.

| What changed | Who acts |
|---|---|
| Only the image digest, with self-update enabled | The running controller reads the system HelmRelease, then fetches the latest Application directly from Kubernetes. It patches only the digest if the release UID and resource version still match. |
| The chart version | Bootstrap must install the pinned chart and its permissions. Run a CLI that supports the declared version. The controller compares the declaration with the live Helm release history, ignoring OCI build metadata. |
| The self-update flag | Run `chomage` to reconcile the grant. |

The reserved Application reports `BootstrapManaged` when the controller cannot access the release, `BootstrapRequired` when the installed chart differs or is unknown, and `ImageReconciled` when the release selects the requested digest. Check the system HelmRelease and Pods for rollout health.

**Review who can edit the Application.** A writer can select code that runs with the operator's privileges. With self-update enabled, Flux applies the Application and the operator acts on the change automatically. With it disabled, review the digest using `chomage --plan` before running `chomage`.

Flux's Helm controller rolls out the updated release in either case. To recover from a broken image, commit and push a working digest and run `chomage`. Removing the Application leaves the platform release in place.

The release references a digest-pinned `OCIRepository` directly. Flux retries failed installs and upgrades every minute. These retries use the release's existing desired values. Check the HelmRelease for readiness.

The [operator chart](../../applications/operator/chart/templates/deployment.yaml) runs the Application and Network controllers as separate Deployments. They share an image and have different service accounts. Each has one replica. Its default rolling update permits one extra Pod and zero unavailable Pods. When the Pod template changes, Kubernetes normally keeps the old Pod while the new image downloads. The new Pod needs spare capacity. Without a readiness probe, Kubernetes can consider it ready before its watches have synchronized.
