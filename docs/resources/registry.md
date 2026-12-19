# Registry

A `Registry` names a location for Chomage images and Helm charts. [Cluster](README.md#cluster) selects one by name with `spec.registry`.

```yaml
apiVersion: chomage.dev/v1
kind: Registry
metadata:
  name: chomage
spec:
  repository: ghcr.io/theking90000/chomage
```

| Field | Meaning |
|---|---|
| `spec.repository` | Registry host and path prefix. Omit the scheme, tag and digest. |
| `spec.credential` | Optional name of an encrypted [Key](key.md) of type `registry` for this host. Omit for anonymous pulls. |

In this example, the chart source is `oci://ghcr.io/theking90000/chomage/charts` and the operator image repository is `ghcr.io/theking90000/chomage/images/operator`. The [Application](application.md) selects the chart package and version. A mirror must serve the pinned `chomage-crds` chart as well as the trusted operator artifacts.

Bootstrap projects private pull credentials into Kubernetes Secrets. After changing a credential in Git, run `chomage` to reconcile those Secrets. Changing an installed chart source requires separate review. See [private registry setup](../gitops.md#registry).
