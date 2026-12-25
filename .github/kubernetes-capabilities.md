# Kubernetes Capabilities

**Design proposal.** A Kubernetes capability expresses one exact operation on
one object or collection. It follows the generic capability contract from
[Authorization](authorization.md#three-concepts). Kubernetes Capabilities
defines the action identifiers, target fields and their meaning.

For example, this capability means reading the Deployment named `frontend`
in the `production` namespace on cluster `primary`.

```yaml
action: kubernetes.chomage.dev/v1/get
target:
  cluster: primary
  namespace: production
  resource: deployments.apps
  name: frontend
```

Omitting `name` would make this `get` invalid. Reading any individual
Deployment in that namespace describes a family of operations. Listing the
Deployments is one operation on the collection.

```yaml
action: kubernetes.chomage.dev/v1/list
target:
  cluster: primary
  namespace: production
  resource: deployments.apps
```

## Actions

The action identifier is `kubernetes.chomage.dev/v1/<verb>`. The `v1`
identifies this capability contract. A capability applies across the served
Kubernetes API versions of the same resource.

| Verb | Operation | Target | `name` |
|---|---|---|---|
| `get` | Read one object | Object | Required |
| `list` | Read the collection | Collection | Forbidden |
| `watch` | Observe changes in the collection | Collection | Forbidden |
| `create` | Create an object in the collection | Collection | Forbidden |
| `update` | Replace one object | Object | Required |
| `patch` | Partially modify one object | Object | Required |
| `delete` | Delete one object | Object | Required |
| `deletecollection` | Delete objects in the collection | Collection | Forbidden |

## Target

The target is a flat map of non-empty strings. Each field has one meaning.

| Field | Presence | Meaning |
|---|---|---|
| `cluster` | Required | Logical identity of one Kubernetes cluster |
| `resource` | Required | Plural resource name qualified by its API group |
| `namespace` | Required for namespaced resources, forbidden for cluster-scoped resources | One namespace on that cluster |
| `name` | Determined by the verb | Exact object name |
| `subresource` | Optional | A specific subresource of the target, such as `status` |

An omitted `namespace` never means all namespaces. An omitted `subresource`
selects the main resource. Keep the subresource separate from `resource`.

```yaml
action: kubernetes.chomage.dev/v1/patch
target:
  cluster: primary
  namespace: production
  resource: deployments.apps
  name: frontend
  subresource: status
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

For example, a Node belongs to the core API group and is cluster-scoped.

```yaml
action: kubernetes.chomage.dev/v1/get
target:
  cluster: primary
  resource: nodes
  name: worker-01
```

## Validity

Use the exact action and field names defined above. Unknown verbs, unknown
fields, empty values, wildcards and patterns are invalid. The target has no
separate `group`, `version` or `apiVersion` field.

The contract describes an operation independently of whether the cluster
serves it, the target exists or anyone has permission to perform it.
