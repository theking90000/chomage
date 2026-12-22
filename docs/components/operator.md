# Chomage operator

The Chomage operator continuously reconciles your cluster with the declarations [Flux](flux.md) applies from Git. It reports the result on each resource it manages.

## Deploying an application

For each [Application](../resources/application.md) you deploy from a Helm chart, the operator keeps a HelmRelease in sync with your declaration. Flux uses it to install and update the application.

If you change the message in [`welcome`](../resources/application.md#example), the operator updates the HelmRelease with the new value. You can follow the progress of the upgrade in the [Application’s status](../resources/application.md#status).

Once you’ve approved the [Registry](../resources/registry.md) and prepared the [workload namespace](../resources/application.md#workload-identity) with the CLI, you can make these changes through Git alone.

## Changes that require the CLI

For a [Permission](../resources/permission.md), the operator compares the access you declared with the grant in Kubernetes. For a [Network](../resources/network.md), it compares the declared network with the configuration the CLI last verified on the machines.

The operator reports any differences. The privileges to change those grants and configure [WireGuard](wireguard.md) stay on your workstation. Run `chomage` to apply the changes.
