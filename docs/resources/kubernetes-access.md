# KubernetesAccess

A KubernetesAccess grants one client in the instance cluster either a built-in cluster role or rules in explicit workload namespaces. Choose exactly one of `spec.clusterRole` and `spec.rules`. It has no network dependency in YAML. The client still needs a route to the private API, for example through a WireGuard peer with [ClusterAccess](cluster-access.md). A [Permission](permission.md) separately controls Application access to the Git editor.

## Cluster-wide access

```yaml
apiVersion: chomage.dev/v1
kind: KubernetesAccess
metadata:
  name: alice
spec:
  clusterRole: view
```

Bootstrap binds the client to one of two [built-in Kubernetes roles](https://kubernetes.io/docs/reference/access-authn-authz/rbac/#user-facing-roles) across all namespaces, including future namespaces. The kubeconfig opens in `default`. Use `kubectl get pods -A` to see workloads across namespaces.

- `view` provides read access to most namespaced resources. By default it excludes Secrets and RBAC objects. Coverage of custom resources such as Flux and Chomage depends on the rules aggregated into the live role.
- `cluster-admin` grants full control, including access to Secrets and the ability to grant further access. Use a separate declaration for administrators. Elevating an existing declaration elevates every unexpired client for its UID when bootstrap applies the change.

## Namespaced rules

```yaml
apiVersion: chomage.dev/v1
kind: KubernetesAccess
metadata:
  name: alice
spec:
  rules:
    - namespaces: [development]
      apiGroups: [""]
      resources: [pods, pods/log, services]
      verbs: [get, list, watch]
    - namespaces: [development]
      apiGroups: [apps]
      resources: [deployments/scale]
      verbs: [get, patch, update]
```

Use physical Kubernetes namespace names, such as `chomage-work-monitoring` for the `monitoring` Application group. Give each rule at least one distinct namespace, exactly one API group, one or more resources and one or more verbs. Rules add together. The first namespace of the first rule becomes the kubeconfig default. The editor suggests `get` and uses `core` for the empty API group.

| API group | Resources | Allowed verbs |
| --- | --- | --- |
| `""` | `pods`, `pods/log`, `services`, `events` | `get`, `list`, `watch` |
| `apps` | `deployments`, `replicasets`, `statefulsets`, `daemonsets` | `get`, `list`, `watch` |
| `batch` | `jobs`, `cronjobs` | `get`, `list`, `watch` |
| `apps` | `deployments/scale`, `statefulsets/scale` | `get`, `patch`, `update` |

Every verb must be valid for every resource in its rule. Wildcards, `kube-*`, `chomage-apps`, `chomage-sync`, `chomage-system`, `chomage-editor` and `chomage-updater` are excluded. Grant log access carefully. Logs can contain sensitive data. Scaling can stop a workload.

## Create and export

Use a CLI and [platform bundle](../gitops.md#chomage-api-definitions) that support the current KubernetesAccess schema. On an existing installation, remove `spec.cluster` from KubernetesAccess declarations and update the platform pin in Git. Run `chomage` to install the new schema. From the trusted instance checkout, create the grant or commit the YAML yourself.

```sh
chomage create kubernetesaccess
chomage --plan
chomage
(umask 077; set -C; chomage export kubeconfig alice > "$HOME/alice.kubeconfig")
```

Flux syncs the declaration. Only bootstrap manages the `chomage-access-<name>` ClusterRoleBinding or the Role and RoleBinding in each target namespace. It withdraws obsolete bindings before granting the new scope. Chomage leaves the built-in ClusterRoles unchanged. The export needs the master password and a reachable cluster. It checks the live declaration and managed grants, then issues a fresh client certificate valid for up to 24 hours, capped by CA expiry. It writes the kubeconfig including its **private key** to stdout. Keep it outside Git. Repeat the export to renew.

With the private API reachable, the recipient can run `kubectl --kubeconfig "$HOME/alice.kubeconfig" get pods`. The client connects to the private control plane selected during export. Export again if that endpoint changes.

## Status

Bootstrap records `Verified=True` with reason `GrantsVerified` after confirming the live UID and grants. Compare `status.observedGeneration` and the condition's observed generation with `metadata.generation`. A stale or missing observation cannot confirm the current declaration. This is the last successful CLI verification. Use `chomage --plan` for a fresh read of the grants. Plan and export leave status unchanged.

## Revocation

Change or delete the declaration, commit and push, then run `chomage`. Until bootstrap applies the change, earlier grants can remain effective. All exports for the same live declaration share the user `chomage:access:<UID>`. A rule change applies to existing clients. After Flux deletes and recreates the object it has a new UID, so export again. Removing a binding withdraws that grant. The certificate can still authenticate until expiry and independent grants can still apply.
