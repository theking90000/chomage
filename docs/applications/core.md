# Chomage operator

The Chomage operator continuously reconciles Applications in your cluster. It reports the result in each resource’s status.

## [Applications](../resources/core/application.md)

When you deploy a Helm chart, the operator keeps the corresponding HelmRelease in sync with your Application. It reads the status of the HelmRelease to report whether [Flux](../integrations/flux.md) has deployed the [declared release](../resources/core/application.md#status).

For Chomage itself, the operator tracks the deployment of the [platform bundle](../resources/core/application.md#the-chomage-platform). If you [delegate self-updates](../resources/updater/update-policy.md#platform-authority), it also updates the digest Flux uses to fetch the bundle.

## Resource definitions

The [extension controller](../../applications/core/extensions/) keeps the [resource definitions supplied by an Application](../resources/core/application.md#resources-supplied-by-an-application) in sync with its chart. It checks the approved chart path and uses the digest you pinned or the one Flux reports for the release.

The controller checks for conflicting API groups before installing the definitions. It reports which definitions Kubernetes has established so the CLI can reconcile access to them.
