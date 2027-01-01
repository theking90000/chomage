# UDPRoute CRD

[Ingress](README.md) uses this namespaced Gateway API resource to forward traffic through one [Edge](../edge/edge.md). The example forwards datagrams on port 1514 of the office Edge to the telemetry Service. The Service port must explicitly use UDP. TCP and UDP listeners can share a port number.

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: UDPRoute
metadata:
  name: telemetry
  namespace: apps
spec:
  parentRefs:
    - group: edge.chomage.dev
      kind: Edge
      name: office
      port: 1514
  rules:
    - backendRefs:
        - name: telemetry
          port: 514
```

## Supported fields

| Field under `spec` | Type | Contract |
| --- | --- | --- |
| `parentRefs` | object[] | One parent with explicit `group: edge.chomage.dev`, `kind: Edge` and the Edge name. Omit namespace and sectionName. |
| `parentRefs[0].port` | integer | Required. Range 1–65535 subject to [port reservations](README.md#listener-conflicts). |
| `rules` | object[] | Exactly one rule with one `backendRefs` entry. |
| `rules[0].backendRefs[0].name` | string | Required Service name. Default group is empty and kind is Service. ExternalName is unsupported. |
| `rules[0].backendRefs[0].port` | integer | Required numeric UDP Service port. |
| `rules[0].backendRefs[0].namespace` | string | Defaults to the route namespace. Another namespace requires a [ReferenceGrant](reference-grant.md) for UDPRoute. |
| `rules[0].backendRefs[0].weight` | integer | Positive, defaults to 1. |

## Route status

Read the conditions in `status.parents` for `ingress.chomage.dev/controller`. `Accepted` covers the parent, supported values and listener conflicts. `ResolvedRefs` covers backend resolution and permission. `Programmed` reports configuration progress. A denied backend receives no listener. Removing the route withdraws its claim on the listener.

[Gateway API definition](../../../applications/ingress/chart/crds/gateway.networking.k8s.io_udproutes.yaml)
