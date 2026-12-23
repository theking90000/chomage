# KubernetesAccess

KubernetesAccess grants a person or a program access to Kubernetes resources. You can grant access across the cluster or limit it to specific namespaces.

Run `chomage` to apply the grant, then [export a kubeconfig](#export-a-kubeconfig) for the recipient. If you change or remove the grant in Git, run `chomage` again for the change to take effect.

## Example

Alice can list Pods in the default namespace for Applications, `chomage-work-default`, and read their logs. Her laptop also needs [network access to the Kubernetes API](../networking/cluster-access.md#example).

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

Grant log access carefully. Logs can contain sensitive data.

## [Spec](../../../applications/core/crds/kubernetesaccesses.yaml)

Use `rules` to limit access to specific namespaces, as in Alice’s example. For cluster-wide access, use `clusterRole` instead.

| Field | Type | Description |
| --- | --- | --- |
| `clusterRole` | string | A [built-in Kubernetes role](https://kubernetes.io/docs/reference/access-authn-authz/rbac/#user-facing-roles) across all namespaces, including future ones. |
| `rules` | list of objects | One or more rules granting access in specific namespaces. |

### Cluster-wide access

`view` grants read access to most namespaced resources. By default it excludes Secrets and RBAC objects. `cluster-admin` grants full control of the cluster, including the ability to grant further access.

### Namespaced rules

In `namespaces`, list the Kubernetes namespaces the recipient can access. For example, to let Alice read logs for the `monitoring` group, replace `chomage-work-default` with `chomage-work-monitoring`. For an [isolated Application](application.md#application-isolation) named `console`, use `chomage-app-console`.

Each rule specifies `namespaces`, `apiGroups`, `resources` and `verbs` as lists. Use one API group per rule. Every verb must apply to every resource in the rule.

| API group | Resources | Allowed verbs |
| --- | --- | --- |
| `""` | `pods`, `pods/log`, `services`, `events` | `get`, `list`, `watch` |
| `apps` | `deployments`, `replicasets`, `statefulsets`, `daemonsets` | `get`, `list`, `watch` |
| `batch` | `jobs`, `cronjobs` | `get`, `list`, `watch` |
| `apps` | `deployments/scale`, `statefulsets/scale` | `get`, `patch`, `update` |

Each rule adds to the access granted by the others. Rules cannot include wildcards, namespaces beginning with `kube-` or Chomage system namespaces.

In a [credential consumer namespace](key.md#delivery-to-an-application), namespaced rules can grant only `get`, `list` or `watch` on `pods`. Exclude `pods/log` and other resources. Obtain the namespace from `delivery.credentials` in `chomage --plan --json` once bootstrap has created it.

## Export a kubeconfig

After running `chomage`, export Alice’s kubeconfig from your trusted checkout. **The file contains the client’s private key.** Keep it outside Git.

```sh
(umask 077; set -C; chomage export kubeconfig alice > "$HOME/alice.kubeconfig")
```

Alice’s certificate is valid for up to 24 hours. Export a new kubeconfig to renew it.

When you change Alice’s permissions and run `chomage`, the change applies to all her unexpired certificates for this grant. If you delete and recreate the grant, her old certificates won’t give her the new access. Export a new kubeconfig for her.

## Status

`Verified=True` means the grants matched the declaration when the CLI last checked them. Compare `status.observedGeneration` with `metadata.generation` to see whether it checked the current declaration. Run `chomage --plan` for a fresh comparison.
