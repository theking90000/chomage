# Flux

[Flux](https://fluxcd.io/flux/) keeps the Chomage resources in your cluster in sync with the `main` branch of your private repository. It reads your YAML files directly, wherever you keep them in the repository.

Flux syncs [resources supplied by Applications](../resources/core/application.md#resources-supplied-by-an-application) separately. This lets it apply an Application while its resource definitions are still missing, even when both declarations are in the same file.

## Helm releases

Flux also reconciles [HelmReleases](https://fluxcd.io/flux/components/helm/helmreleases/). For each one, it fetches the chart and uses Helm to install or upgrade the release with the specified values.

For example, when you change the message in [`welcome`](../resources/core/application.md#example) and push to `main`, Flux applies the updated Application to Kubernetes. The [Chomage operator](../applications/core.md) updates the HelmRelease. Flux then upgrades the release with the new message.

Flux continues to check the release between commits. If someone edits the message directly in the [chart’s ConfigMap](../../applications/http/chart/), Flux restores the value from the release.

## Chomage releases

Flux fetches the [Chomage release](../resources/core/application.md#the-chomage-platform) as an OCI bundle. It installs the resource definitions first so Kubernetes can accept your declarations. It then applies the HelmReleases for each component of the [distribution](../concepts/distribution.md) from the same bundle.
