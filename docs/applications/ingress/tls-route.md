# TLSRoute CRD

[Ingress](README.md) uses this namespaced Gateway API resource to forward traffic through one [Edge](../edge/edge.md). The example selects a TCP Service using the TLS server name (SNI). The backend handles the handshake and provides its own certificate. Supply at least one unique hostname. HTTPS and passthrough can share port 443 when their names do not overlap, including wildcard matches.

Ingress requests DNS by default. Set the annotation `ingress.chomage.dev/dns: "false"` for external DNS. HTTP and TLS routes sharing a hostname must agree on Edge and DNS settings across ports.

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: TLSRoute
metadata:
  name: mqtt
  namespace: apps
spec:
  parentRefs:
    - group: edge.chomage.dev
      kind: Edge
      name: internet
      port: 443
  hostnames: [mqtt.example.com]
  rules:
    - backendRefs:
        - name: mqtt
          port: 8883
```

## Supported fields

| Field under `spec` | Type | Contract |
| --- | --- | --- |
| `parentRefs` | object[] | One parent with explicit `group: edge.chomage.dev`, `kind: Edge` and the Edge name. Omit namespace and sectionName. |
| `parentRefs[0].port` | integer | Optional, default 443. Range 1–65535 subject to [port reservations](README.md#listener-conflicts). |
| `hostnames` | string[] | Required SNI names, unique within this route. |
| `rules` | object[] | Exactly one rule with one `backendRefs` entry. |
| `rules[0].backendRefs[0].name` | string | Required Service name. Default group is empty and kind is Service. ExternalName is unsupported. |
| `rules[0].backendRefs[0].port` | integer | Required numeric TCP Service port. |
| `rules[0].backendRefs[0].namespace` | string | Defaults to the route namespace. Another namespace requires a [ReferenceGrant](reference-grant.md) for TLSRoute. |
| `rules[0].backendRefs[0].weight` | integer | Positive, defaults to 1. |

## Route status

Read the conditions in `status.parents` for `ingress.chomage.dev/controller`. `Accepted` covers the parent, supported values and listener conflicts. `ResolvedRefs` covers backend resolution and permission. `Programmed` reports configuration progress. A denied backend receives no listener. Removing the route withdraws its claim on the listener.

[Gateway API definition](../../../applications/ingress/chart/crds/gateway.networking.k8s.io_tlsroutes.yaml)
