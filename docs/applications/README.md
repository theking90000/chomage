# Applications

Applications extend a cluster independently. Installing [DNS](dns/README.md), for example, makes Domain and DNSBinding declarations available.

## Addresses and traffic

| Application | Capability | Integration |
| --- | --- | --- |
| [Edge](edge/README.md) | Track selected addresses on machines | DNS and Ingress can follow the same group. |
| [DNS](dns/README.md) | Publish records at a provider | Fixed records work independently of Edge. |
| [Certs](certs/README.md) | Issue and renew TLS certificates | Uses DNS for domain validation. |
| [Ingress](ingress/README.md) | Route HTTP and HTTPS to Services | Uses Edge and can request DNS records and certificates. |
| [Single sign-on](sso/README.md) | Sign in with Pocket ID passkeys and grant access by group | Uses a storage class and a dedicated HTTPS domain. |

## Application data

| Application | Capability | Integration |
| --- | --- | --- |
| [Storage](storage/README.md) | Keep files on one machine | Uses a local storage pool on that machine. |
| [Portable Storage](portable-storage/README.md) | Recover a local volume on another machine | Uses Backup to restore a snapshot on an eligible storage pool. |
| [Remote Storage](remote-storage/README.md) | Mount directories from an external provider | Uses rclone to access remote files. |
| [Backup](backup/README.md) | Back up a filesystem claim and restore a snapshot to a new claim | Stores Restic snapshots on S3-compatible storage. |
| [Backup Scheduler](backup-scheduler/README.md) | Schedule recurring PVC backups | Creates Backup requests and tracks their results. |

## Automation and metrics

| Application | Capability | Integration |
| --- | --- | --- |
| [GitWatch](git-watch/README.md) | Trigger a refresh after a Git push | Uses GitHub or GitLab webhooks to notify Flux. |
| [Git Editor](git-editor.md) | Let trusted applications review and publish changes to Git | Writes to the branch selected by GitSync. |
| [Auto Updater](auto-updater.md) | Update selected packages automatically | Uses Git Editor to commit new chart digests. |
| [Metrics Server](metrics-server.md) | Report CPU and memory usage for pods and nodes | Supplies measurements to Kubernetes autoscalers. |
| [Metrics](metrics.md) | Query historical measurements | Prometheus discovers annotated pods automatically. |
| [Grafana](grafana/README.md) | Build and share dashboards | Uses persistent storage and supports optional Pocket ID sign-in. |

## Install an application

Run `chomage add edge` in your cluster repository to select a chart and review the resulting commit. The helper resolves the selected tag to a digest. You can also declare the same installation directly.

For the CLI path, publish the reviewed commit to the [tracked branch](../init-example.md#sync-from-git). The Package reports `status.ready: true` for the current generation when the release is ready. Some helpers, including Edge and DNS, offer resource configuration when you run them again after declaring the Package. This second use configures the installed application.

## Check capacity before an install or upgrade

Kubernetes uses CPU and memory requests to place each Pod. A request of
`100m` represents one tenth of a CPU core. A container can use more than
its request. Leave room for startup, backups and other peaks.

Count all containers that run together. For example, the default
[Grafana](grafana/README.md#install) Pod requests 120m CPU and 384 MiB
including its two sidecars. For a DaemonSet such as the Portable Storage
node service, allow 30m CPU and 48 MiB on **each eligible node**.

Check whether the rollout starts a new Pod before stopping the old one.
For example, the [Chomage operator](../resources/packages.chomage.dev/package.md#operator-settings)
needs room for both during an upgrade. Use historical measurements from
similar workloads to estimate peak usage.

If a Pod stays Pending, check its events and the node's allocated requests.
Replace the names below with those from your cluster.

```sh
kubectl describe pod -n chomage-grafana grafana-example
kubectl describe node worker-1
```

Look for `Insufficient cpu` or `Insufficient memory`. With
[Metrics Server](metrics-server.md), `kubectl top pods -A --containers`
shows recent usage. A node can look idle while its existing requests
leave too little capacity for another Pod.

## Declare a Package in YAML

A [Repository](../resources/packages.chomage.dev/package.md) describes where to find charts. Reuse it across installations. Each Package selects one chart and pins its exact content. In all examples, replace the digest placeholder with the chart's OCI manifest digest. You can obtain it with `oras resolve ghcr.io/theking90000/chomage/charts/edge:main` for Edge, substituting the chart name for other applications.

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
  name: edge
spec:
  repositoryRef: {name: official}
  chart: edge
  digest: "sha256:<64 hexadecimal characters>"
```

Application pages use this same `official` repository. Optional installation settings go under `spec.values`. The published chart supplies its image unless you override `image`.

Publish the declarations in the same way or run `chomage-k8s` to publish the Package. Use branch synchronization for the application's own resources. Allow the application to install its API first. Flux retries declarations that arrive before their resource types. A retained resource definition alone provides no application behavior after uninstall.

## Upgrade or roll back

Changing a tag in the registry leaves a pinned installation unchanged. Commit the new digest and compatible values to upgrade. Check schema compatibility and data migrations before reverting to an older digest. Existing custom resource definitions can survive upgrades unchanged.

## Remove an application

Review the application's data retention and cleanup requirements first. Retire its resources while the application can still process them. Then remove the Package from the synchronized branch. **Flux can uninstall the release**, including the operator if you remove its Package. Keep Flux running through cleanup. [Workstation-only publication](../resources/packages.chomage.dev/package.md#flux) has different removal semantics.
