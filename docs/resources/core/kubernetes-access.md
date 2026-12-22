# KubernetesAccess

KubernetesAccess grants a person or a program access to Kubernetes resources. You can grant access across the cluster or limit it to specific namespaces.

Run `chomage` to apply the grant, then [export a kubeconfig](#export-a-kubeconfig) for the recipient. If you change or remove the grant in Git, run `chomage` again for the change to take effect.

## Example

Alice can list Pods in the default workload group and read their logs. Her laptop also needs [network access to the Kubernetes API](../networking/cluster-access.md#example).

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

## [Spec](../../../applications/core/crds/kubernetesaccesses.yaml)

Choose one of `clusterRole` and `rules`.

| Field | Type | Description |
| --- | --- | --- |
| `clusterRole` | string | A [built-in Kubernetes role](https://kubernetes.io/docs/reference/access-authn-authz/rbac/#user-facing-roles) across all namespaces, including future ones. |
| `rules` | list of objects | One or more rules granting access in specific namespaces. |

### Cluster-wide access

`view` grants read access to most namespaced resources. By default it excludes Secrets and RBAC objects. `cluster-admin` grants full control of the cluster, including the ability to grant further access.

### Namespaced rules

Each rule specifies `namespaces`, `apiGroups`, `resources` and `verbs` as lists. Use one API group per rule and the Kubernetes namespace for each [workload group](application.md#application-isolation). For example, use `chomage-work-monitoring` for the `monitoring` group and `chomage-app-console` for an isolated Application named `console`. Every verb must apply to every resource in the rule.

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

The certificate is valid for up to 24 hours. Export a new kubeconfig to renew it. Changes to the grant apply to every unexpired certificate for the same identity. Deleting and recreating the resource gives it a new identity.

## Status

`Verified=True` means the grants matched the declaration when the CLI last checked them. Compare `status.observedGeneration` with `metadata.generation` to see whether it checked the current declaration. Run `chomage --plan` for a fresh comparison.
