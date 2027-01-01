# Applications

An application is software you can install and update independently. A
[Package](../resources/packages.chomage.dev/package.md) describes one
installation. For example, you can upgrade Git Editor by changing its Package
while the operator keeps running at its current version.

## Available applications

[Git Editor](git-editor.md) lets other cluster components read YAML declarations,
preview changes and publish reviewed edits to a Git branch over HTTP.

[Auto Updater](auto-updater.md) tracks chart tags or SemVer ranges and
commits selected digests through Git Editor.

[Edge](edge/README.md) tracks the addresses you select on Kubernetes nodes.
See the [Edge resource](edge/edge.md) for member selectors and status.

[DNS](dns/README.md) publishes records and follows Edge addresses.

[Certs](certs/README.md) issues and renews TLS certificates through DNS-01.

[Ingress](ingress/README.md) routes HTTP and HTTPS traffic from Edge addresses
to Kubernetes Services through Envoy.

[Storage](storage/README.md) provisions local PVs for scheduled claims.

[Portable Storage](portable-storage/README.md) moves a filesystem claim
between machines by restoring a verified Restic snapshot.

[Remote Storage](remote-storage/README.md) mounts existing directories or gives each claim a separate path through rclone.

[Backup](backup/README.md) saves a filesystem PVC to a Restic repository
and restores a selected snapshot into an empty PVC.

[GitWatch](git-watch.md) routes authenticated Git push events to Flux.

[Metrics Server](metrics-server.md) supplies CPU and memory usage for `kubectl top` and autoscaling.

## Install an application

1. Choose a [Repository](../resources/packages.chomage.dev/package.md) for
   the Helm chart. The official Chomage charts live at
   `oci://ghcr.io/theking90000/chomage/charts`.
2. Select a chart and pin its OCI manifest digest in `Package.spec.digest`.
   The chart selects the container image. Each application guide describes
   its settings under `spec.values`.
3. Commit the declarations to the branch tracked by
   [GitSync](../resources/git.chomage.dev/git-sync.md). You can also publish
   a committed inventory from your workstation with `chomage-k8s`.

The Package reconciler maintains an OCIRepository and a HelmRelease in
`chomage-system`. Flux retrieves the chart and applies it. Check the Package
first, then inspect Flux if the application has not become ready.

```sh
kubectl get package git-editor -o yaml
kubectl -n chomage-system describe ocirepository git-editor
kubectl -n chomage-system describe helmrelease git-editor
```

## Upgrade or roll back

Commit the new chart digest to update the installation. Moving a registry
tag has no effect on a pinned Package. To return to an earlier release,
restore its digest and compatible values from Git. Check the application's
data migration requirements before rolling back.

To remove an installation, follow the [Package removal instructions](../resources/packages.chomage.dev/package.md#flux).
GitSync leaves running resources in place when their declarations disappear.
