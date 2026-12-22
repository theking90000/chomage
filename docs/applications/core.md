# Chomage operator

The Chomage operator continuously reconciles Applications in your cluster. It reports the result in each resource’s status.

## [Applications](../resources/core/application.md)

When you deploy a Helm chart, the operator keeps the corresponding HelmRelease in sync with your Application. It reads the status of the HelmRelease to report whether [Flux](../integrations/flux.md) has deployed the [declared release](../resources/core/application.md#status).

For Chomage itself, the operator tracks the deployment of the [platform bundle](../resources/core/application.md#the-chomage-platform). If you [delegate self-updates](../resources/updater/update-policy.md#platform-authority), it also updates the digest Flux uses to fetch the bundle.

## Resource definitions

For each ordinary Application, the operator maintains an OCIRepository and a Kustomization in `chomage-apps`. The OCIRepository selects the [resource definitions](../resources/core/application.md#resources-supplied-by-an-application) from the chart at the digest you pinned or the one Flux reports for the release. Flux keeps the definitions in sync and retains them when you remove the Application.

## Workload access

The [access controller](../../applications/core/access/) reconciles the [workload namespace and identities](../resources/core/application.md#workload-identity) for each Application from an approved Registry.

Once Kubernetes serves an API listed in the Kustomization’s inventory, the controller grants Flux access to sync your declarations in `chomage-apps`. An isolated Application can read and watch the resources it provides and update their status where the API allows it.
