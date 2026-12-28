# Kubernetes Capabilities

> **Scope.** This vocabulary can describe one requested operation. The
> [access example](design/examples/infrastructure/access.md) separates
> the requested operations from policy and observed access.

**Design proposal.** A Kubernetes capability describes one verb on a resource.
Optional fields narrow its scope. It follows the generic capability contract
from [Authorization](authorization.md#three-concepts).

The caller selects one Kubernetes cluster through the environment it
provides. Every capability in that environment refers to that cluster.
The target has no `cluster` field.

For example, this capability covers reading individual Deployments with any
name in any namespace.

```yaml
action: kubernetes.chomage.dev/v1/get
target:
  resource: deployments.apps
```

Adding `namespace` and `name` limits the same action to the Deployment named
`frontend` in `production`.

```yaml
action: kubernetes.chomage.dev/v1/get
target:
  resource: deployments.apps
  namespace: production
  name: frontend
```

## Target

The target is a flat map of non-empty strings. Only `resource` is required.

| Field | Presence | Meaning |
|---|---|---|
| `resource` | Required | Plural resource name qualified by its API group |
| `namespace` | Optional | Restrict a namespaced resource to one namespace |
| `name` | Optional for object verbs | Restrict the operation to one object name |
| `subresource` | Optional | Select a specific subresource, such as `status` |

For namespaced resources, `name` and `namespace` are independent restrictions.
For example, with `get` on `deployments.apps`, the four combinations mean the
following.

| `namespace` | `name` | Scope |
|---|---|---|
| Omitted | Omitted | Any Deployment in any namespace |
| `production` | Omitted | Any Deployment in `production` |
| Omitted | `frontend` | The Deployment named `frontend` in any namespace |
| `production` | `frontend` | The Deployment named `frontend` in `production` |

Omit `namespace` for cluster-scoped resources such as `nodes`.

Omitting `subresource` selects the main resource. Each subresource has its
own identity. For example, this capability covers patching the status of
any Deployment in `production`.

```yaml
action: kubernetes.chomage.dev/v1/patch
target:
  resource: deployments.apps
  namespace: production
  subresource: status
```

## Actions

The action identifier is `kubernetes.chomage.dev/v1/<verb>`. The `v1`
identifies this capability contract. A capability applies across the served
Kubernetes API versions of the same resource.

| Verb | Operation | `name` |
|---|---|---|
| `get` | Read an individual object | Optional |
| `list` | Read a collection | Forbidden |
| `watch` | Observe changes in a collection | Forbidden |
| `create` | Create an object in a collection | Forbidden |
| `update` | Replace an individual object | Optional |
| `patch` | Partially modify an individual object | Optional |
| `delete` | Delete an individual object | Optional |
| `deletecollection` | Delete objects in a collection | Forbidden |

Omitting a restriction broadens the scope of the selected verb only.
For example, `get` without `name` covers individual reads by any name.
Reading the collection requires a separate `list` capability.

```yaml
action: kubernetes.chomage.dev/v1/list
target:
  resource: pods
  namespace: production
```

## Resource identity

Use `<plural>.<apiGroup>`. The first dot separates the plural from the
entire group. For the core API group, use the plural alone.

| Resource | `resource` |
|---|---|
| Pods | `pods` |
| Nodes | `nodes` |
| Deployments | `deployments.apps` |
| Jobs | `jobs.batch` |
| CustomResourceDefinitions | `customresourcedefinitions.apiextensions.k8s.io` |

## Validity

Use the exact action and field names defined above. Unknown verbs, unknown
fields, empty values, wildcards and patterns are invalid. The target has no
separate `group`, `version` or `apiVersion` field.

The contract describes an operation independently of whether a cluster
serves it, the target exists or anyone has permission to perform it.
