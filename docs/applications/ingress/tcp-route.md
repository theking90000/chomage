# TCPRoute CRD

[Ingress](README.md) uses this namespaced Gateway API resource to forward traffic through one [Edge](../edge/edge.md). The example forwards connections on port 15432 of the office Edge to the database Service. Restrict source addresses before publishing a database. The application must provide its own authentication and encryption.

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: TCPRoute
metadata:
  name: database
  namespace: apps
spec:
  parentRefs:
    - group: edge.chomage.dev
      kind: Edge
      name: office
      port: 15432
  rules:
    - backendRefs:
        - name: database
          port: 5432
```

## Supported fields

| Field under `spec` | Type | Contract |
| --- | --- | --- |
| `parentRefs` | object[] | One parent with explicit `group: edge.chomage.dev`, `kind: Edge` and the Edge name. Omit namespace and sectionName. |
| `parentRefs[0].port` | integer | Required. Range 1–65535 subject to [port reservations](README.md#listener-conflicts). |
| `rules` | object[] | Exactly one rule with one `backendRefs` entry. |
| `rules[0].backendRefs[0].name` | string | Required Service name. Default group is empty and kind is Service. ExternalName is unsupported. |
| `rules[0].backendRefs[0].port` | integer | Required numeric TCP Service port. |
| `rules[0].backendRefs[0].namespace` | string | Defaults to the route namespace. Another namespace requires a [ReferenceGrant](reference-grant.md) for TCPRoute. |
| `rules[0].backendRefs[0].weight` | integer | Positive, defaults to 1. |

## Route status

Read the conditions in `status.parents` for `ingress.chomage.dev/controller`. `Accepted` covers the parent, supported values and listener conflicts. `ResolvedRefs` covers backend resolution and permission. `Programmed` reports configuration progress. A denied backend receives no listener. Removing the route withdraws its claim on the listener.

[Gateway API definition](../../../applications/ingress/chart/crds/gateway.networking.k8s.io_tcproutes.yaml)
