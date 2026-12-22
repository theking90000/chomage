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

### Access controller permissions

The CLI grants the `chomage-access` ServiceAccount in `chomage-system` the [permissions](../../integrations/flux/resources/access.go) it needs to reconcile access when you add, update or remove an Application in Git.

| What the controller can do | Why |
| --- | --- |
| Read Applications, Registries, Registry approvals, HelmReleases, OCIRepositories, Kustomizations and CRDs | Check that the Registry is approved and identify the APIs the selected chart provides. |
| Read, list and create namespaces | Find or create the shared or isolated workload namespace. The controller cannot delete namespaces. |
| Read, create and delete ServiceAccounts | Give Helm an installer identity and each isolated Application its own runtime identity. |
| Read, create and delete the `chomage-release` RoleBinding in workload namespaces | Grant Helm the [shared or isolated installer role](../../integrations/flux/resources/workload.go) in each namespace and withdraw it after the last release is uninstalled. |
| List, create and delete Roles and RoleBindings in `chomage-apps` and update Roles there | Adjust access for Flux and isolated Applications as the chart’s resource definitions change. |
| Read the GitRepository and both instance Kustomizations in `chomage-sync` | Wait for Flux to finish removing resources before withdrawing its access. |

For example, the controller can grant Flux permission to create an [HTTPMessage](../resources/core/application.md#resources-supplied-by-an-application) even though it cannot create one itself. Kubernetes requires [`escalate`](https://kubernetes.io/docs/reference/access-authn-authz/rbac/#restrictions-on-role-creation-or-update) to include that permission in a Role and [`bind`](https://kubernetes.io/docs/reference/access-authn-authz/rbac/#restrictions-on-role-binding-creation-or-update) to assign the Role to Flux. The controller has both permissions on Roles in `chomage-apps`. It can also bind the two installer ClusterRoles.

Kubernetes admission policies restrict which namespaces and ServiceAccounts the controller can create, which permissions it can grant and who can receive them. Chomage trusts the controller to verify that each API belongs to the Application receiving access.

Only the CLI can [approve a Registry](../resources/core/registry.md), grant [editor access](../resources/editor/permission.md) or grant [direct access to Kubernetes](../resources/core/kubernetes-access.md).
