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

**Changing this digest in Git alone does not upgrade the operator.** Flux applies the edited Application in `chomage-apps`. The running controller skips its own name, including status updates. Bootstrap owns the separate HelmRelease in `chomage-system`, outside the controller's write permissions.

The [CLI](../../configuration/intent/services.go) pins the trusted chart version, chart digest and image digest. It rejects a different image digest. The [repair logic](../../integrations/flux/delivery/match.go) can add missing retry settings but cannot replace an installed operator image. Removing the Application leaves the platform release in place.

The release references a digest-pinned `OCIRepository` directly. Flux retries failed installs and upgrades every minute. These retries use the release's existing desired values. Check the HelmRelease for readiness.

The [operator Deployment](../../applications/operator/chart/templates/deployment.yaml) has one replica. Its default rolling update permits one extra Pod and zero unavailable Pods. When the Pod template changes, Kubernetes normally keeps the old Pod while the new image downloads. The new Pod needs spare capacity. Without a readiness probe, Kubernetes can consider it ready before its watches have synchronized.
