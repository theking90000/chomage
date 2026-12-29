# HTTPRoute CRD

After [installing Ingress](README.md), commit this route alongside the
`web` Service in namespace `apps`. It sends requests for `www.example.com`
to Service port 80 through the [Gateway](gateway.md) for Edge `internet`.

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: web
  namespace: apps
spec:
  parentRefs:
    - name: internet
      namespace: chomage-ingress
  hostnames: [www.example.com]
  rules:
    - backendRefs:
        - name: web
          port: 80
```

## DNS and HTTPS

By default, Ingress requests DNS publication and redirects HTTP to HTTPS.
To serve plain HTTP with externally managed DNS, add these annotations
under `metadata`. Each setting works independently.

```yaml
annotations:
  ingress.chomage.dev/dns: "false"
  ingress.chomage.dev/https: "false"
```

Disabling DNS publication only skips the route's address records. Automatic
HTTPS still uses DNS-01 challenges through Certs. To reuse a wildcard
certificate, see [ReferenceGrant](reference-grant.md).

## Routing rules

This implementation supports one whole Gateway per route, explicit hostnames
(including leftmost wildcards), Exact and PathPrefix matches and weighted
same-namespace TCP Service references with numeric Service ports. Put all
paths for one host in one route. The oldest claim wins, with namespace/name
breaking ties. Each Gateway reserves one HTTP listener and supports up to
63 HTTPS hostnames. Unsupported matches or filters prevent backend routing.
If a backend cannot be resolved, its share of traffic receives HTTP 500.
Other backends keep their weights and unrelated paths continue routing.
Use Service `internalTrafficPolicy: Local` to restrict forwarding to ready
endpoints on the receiving node. Schedule the workload independently.

## Check the route

Run `kubectl -n apps get httproute web -o yaml` and inspect
`status.parents` for `ingress.chomage.dev/controller`.

| Condition | What to check when false |
| --- | --- |
| `Accepted` | Check the Gateway name and namespace, hostname conflicts and supported rules. |
| `ResolvedRefs` | Check the Service and its numeric TCP port. Inspect EndpointSlices for ready targets. |
| `DNSReady` | Inspect the [DNSBinding](../dns/dns-binding.md) and its publication status. |
| `TLSReady` | Inspect the [Certificate](../certs/certificate.md), Secret and any cross-namespace permissions. |

[API definition](../../../applications/ingress/chart/crds/gateway.networking.k8s.io_httproutes.yaml)
