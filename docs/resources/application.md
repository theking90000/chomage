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

By default, bootstrap installs only a trusted image. To delegate future image updates, add this setting to the existing Cluster.

```yaml
spec:
  operator:
    selfUpdate: true
```

For the first upgrade from the original operator, set `Application/chomage-operator.spec.values.image.digest` to `sha256:c2ce99061b5f02567de6f55f524187201360f04f0b07c8a892f8d922f38feada` in the same commit. The original controller ignores its own Application.

After pushing, run `chomage` with the master passphrase. Use `chomage --plan` to preview the changes. **Only enable this if you trust everyone who can edit the Application to run code as the operator.** Bootstrap installs the trusted starting image and checks the admission policy before granting access. A Git edit alone cannot grant permission.

After that, push a new digest to the Application. Flux applies the Application, the operator watches it and patches only `spec.values.image.digest` on `chomage-system/chomage-operator`, and Flux's Helm controller rolls out the Deployment. A later Git revert follows the same path while a functioning operator is running. Bootstrap owns the chart, repository, accounts and permissions. Removing the Application leaves the platform release in place.

To revoke access, set `selfUpdate: false`, restore the pinned Application digest above in the same commit, push and run `chomage`. Bootstrap withdraws the grant before restoring the image. This also works if a bad image stopped the operator.

The release references a digest-pinned `OCIRepository` directly. Flux retries failed installs and upgrades every minute. These retries use the release's existing desired values. Check the HelmRelease for readiness.

The [operator Deployment](../../applications/operator/chart/templates/deployment.yaml) has one replica. Its default rolling update permits one extra Pod and zero unavailable Pods. When the Pod template changes, Kubernetes normally keeps the old Pod while the new image downloads. The new Pod needs spare capacity. Without a readiness probe, Kubernetes can consider it ready before its watches have synchronized.
