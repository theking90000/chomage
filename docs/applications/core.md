# Chomage operator

The Chomage operator continuously reconciles Applications, Permissions and Networks in your cluster. It reports the result in each resource’s status.

## [Applications](../resources/core/application.md)

When you deploy a Helm chart, the operator keeps the corresponding HelmRelease in sync with your Application. It reads the status of the HelmRelease to report whether [Flux](../integrations/flux.md) has deployed the [declared release](../resources/core/application.md#status).

For Chomage itself, the operator tracks the deployment of the [platform bundle](../resources/core/application.md#the-chomage-platform). If you [delegate self-updates](../resources/updater/update-policy.md#platform-authority), it also updates the digest Flux uses to fetch the bundle.

## [Permissions](../resources/editor/permission.md)

The operator checks whether the grant in Kubernetes matches the [editor](editor.md) access declared in the Permission. Only the CLI can grant or revoke access.

## [Networks](../resources/networking/network.md)

The operator compares each declared network with the configuration the CLI last verified on the machines. If you add a [NetworkMember](../resources/networking/network-member.md) to the management network, the operator reports that you need to run `chomage` to apply and verify the new configuration.
