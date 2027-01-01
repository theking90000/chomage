# Gateway CRD

[Ingress](README.md) maintains one Gateway per [Edge](../edge/edge.md).
An Edge named `internet` produces the following Gateway before any HTTPS
routes attach. Inspect it with `kubectl -n chomage-ingress get gateway internet -o yaml`.

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata:
  name: internet
  namespace: chomage-ingress
spec:
  gatewayClassName: chomage
  listeners:
    - name: http
      protocol: HTTP
      port: 80
      allowedRoutes:
        namespaces: {from: All}
        kinds: [{group: gateway.networking.k8s.io, kind: HTTPRoute}]
```

Change the Edge or [HTTPRoute](http-route.md) in Git. Ingress overwrites
manual changes to the Gateway. It reserves one HTTP listener and supports
up to 63 HTTPS hostnames per Gateway on port 443. Edges share a listener
only when the node, address and port match.

## Read status

- `AddressNotAssigned` means the Edge has no fresh resolved addresses.
  Check the Edge member observations.
- `Programmed=False` with reason `Pending` can indicate a backend or TLS
  problem, or an Envoy that has yet to acknowledge the configuration.
  Check the route conditions and `kubectl -n chomage-ingress logs deployment/ingress`.
- `AddressesTruncated=True` means the Gateway status reached its limit of
  16 addresses. Ingress still configures every resolved member. See the
  Edge for the complete list.

[API definition](https://github.com/kubernetes-sigs/gateway-api/blob/v1.6.2/config/crd/standard/gateway.networking.k8s.io_gateways.yaml)
