# Flux

[Flux](https://fluxcd.io/flux/) keeps the Chomage resources in your cluster in sync with the `main` branch of your private repository. It reads your YAML files directly, wherever you keep them in the repository.

## From Git to a running application

When you change the message in [`welcome`](../resources/application.md#example) and push to `main`, Flux applies the updated Application to Kubernetes. The [Chomage operator](operator.md) updates the corresponding [HelmRelease](https://fluxcd.io/flux/components/helm/helmreleases/).

Flux then uses Helm to upgrade the release. The [chart](../../applications/catalog/http/chart/) puts the message in a ConfigMap that Kubernetes mounts in the Pod. Once Kubernetes refreshes the mounted file, `welcome` serves the new message at `/message.txt`.

Flux continues to check the release between commits. If someone edits the ConfigMap directly in Kubernetes, Flux restores the message from the release.

## Deploying Chomage

The CLI configures Flux to fetch the [Chomage release](../resources/application.md#the-chomage-platform) as an OCI bundle. Flux installs the resource definitions first so Kubernetes can accept your declarations. The same bundle supplies the releases for the [operator](operator.md), [editor](editor.md) and [updater](updater.md).
