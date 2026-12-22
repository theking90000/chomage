# KubernetesAccess

KubernetesAccess defines what one client can do in Kubernetes. You can grant a role across the cluster or specify rules for individual namespaces.

The client needs a route to the private Kubernetes API, for example through a WireGuard peer with [ClusterAccess](cluster-access.md). To give an Application access to resources in Git, use a [Permission](permission.md).

Run `chomage` to grant, change or revoke access. Until you do, earlier grants can remain in effect even after you remove the declaration from Git.

## Example

`alice` can list Pods in the default workload group and read their logs.

```yaml
apiVersion: chomage.dev/v1
kind: KubernetesAccess
metadata:
  name: alice
spec:
  rules:
    - namespaces: [chomage-work-default]
      apiGroups: [""]
      resources: [pods, pods/log]
      verbs: [get, list]
```

## Spec

Choose one of `clusterRole` and `rules`.

| Field | Type | Description |
| --- | --- | --- |
| `clusterRole` | string | A [built-in Kubernetes role](https://kubernetes.io/docs/reference/access-authn-authz/rbac/#user-facing-roles) across all namespaces, including future ones. |
| `rules` | list of objects | One or more rules granting access in specific namespaces. |

### Cluster-wide access

`view` grants read access to most namespaced resources. By default it excludes Secrets and RBAC objects. `cluster-admin` grants full control of the cluster, including the ability to grant further access.

### Namespaced rules

Each rule specifies `namespaces`, `apiGroups`, `resources` and `verbs` as lists. Use the actual Kubernetes [namespace names](application.md#workload-identity) and one API group per rule. Every verb must apply to every resource in the rule.

| API group | Resources | Allowed verbs |
| --- | --- | --- |
| `""` | `pods`, `pods/log`, `services`, `events` | `get`, `list`, `watch` |
| `apps` | `deployments`, `replicasets`, `statefulsets`, `daemonsets` | `get`, `list`, `watch` |
| `batch` | `jobs`, `cronjobs` | `get`, `list`, `watch` |
| `apps` | `deployments/scale`, `statefulsets/scale` | `get`, `patch`, `update` |

Rules are additive. Wildcards, `kube-*` and the Chomage system namespaces are excluded. Grant log access carefully. Logs can contain sensitive data.

## Export a kubeconfig

After applying the grant, export a kubeconfig from the trusted checkout. **The file contains the client’s private key.** Keep it outside Git.

```sh
(umask 077; set -C; chomage export kubeconfig alice > "$HOME/alice.kubeconfig")
```

The certificate is valid for up to 24 hours. Export again to renew it. Changes to the grant affect every unexpired certificate for the same declaration. If you delete and recreate the resource, export a new kubeconfig for the new identity.

## Status

`Verified=True` means the grants matched the declaration when the CLI last checked them. Compare `status.observedGeneration` with `metadata.generation` to see whether it checked the current declaration. Run `chomage --plan` for a fresh comparison.
