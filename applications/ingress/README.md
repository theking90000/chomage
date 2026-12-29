# Ingress

Run `chomage add ingress` once per cluster. The package supplies the
GatewayClass, Gateway, ReferenceGrant and HTTPRoute definitions from the standard
[Gateway API v1.6.2 bundle](https://github.com/kubernetes-sigs/gateway-api/tree/v1.6.2/config/crd/standard),
a controller and one Envoy per Linux node. Helm keeps existing CRDs.
Check compatibility before installing alongside another Gateway implementation.

Edge, DNS and Certs are independent packages. The controller retries failed
watches and reads the inventory again every ten seconds. It stays unready
until it can list Edges. An empty list is fine. Each Edge gets a Gateway
of the same name in `chomage-ingress`, using GatewayClass `chomage`.

## Expose a Service

For a Service named `web` in `apps` and an Edge named `internet`, declare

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

Ingress requests a DNSBinding following the Edge for each hostname and
looks for a covering Chomage Certificate. Port 80 redirects to HTTPS. Port 443 requires a current
Certificate and a matching TLS Secret. For external DNS, set the HTTPRoute
annotation `ingress.chomage.dev/dns: "false"`. Automatic HTTPS still needs
DNS-01 through Certs. For HTTP only, set `ingress.chomage.dev/https: "false"`.

This implementation supports one whole Gateway per route, explicit hostnames
(including leftmost wildcards), Exact and PathPrefix matches and weighted
same-namespace TCP Service references with numeric Service ports. Put all
paths for one host in one route. The oldest claim wins, with namespace/name
breaking ties. Each Gateway reserves one HTTP listener and supports up to
63 HTTPS hostnames. Unsupported matches or filters prevent backend routing.
Use Service `internalTrafficPolicy: Local` to restrict forwarding to ready
endpoints on the receiving node. Schedule the workload independently.

## Share a certificate

Declare a single Certificate for `app1.example.com` and `app2.example.com`
without changing either HTTPRoute.

```yaml
apiVersion: certs.chomage.dev/v1
kind: Certificate
metadata:
  name: apps
  namespace: chomage-ingress
spec:
  secretName: apps-tls
  dnsNames: ["*.example.com"]
```

Ingress prefers an independently declared exact name, then a wildcard
covering one label. Add `example.com` separately to cover the apex.
Equally preferred matches set `TLSReady=False` with `AmbiguousCertificate`.
A pending or failed match prevents duplicate requests. A previously valid,
authorized certificate can continue serving while the preferred one issues.

Only uncovered names get an automatic Certificate. If the HTTPRoute arrives
first, issuance may already have started. Ingress retires the automatic
request after the Gateway switches and its proxies acknowledge the new
configuration. Removing the shared declaration restores automatic requests
and can interrupt HTTPS during issuance. Each participating node receives
the shared private key, including nodes on different Edges.

### Share from another namespace

To keep the Certificate in `security`, create both permissions below in
that namespace. The ReferenceGrant permits the Gateway reference. The Role
and binding allow the controller to read just the named Secret. Install the
permissions and Certificate before the routes to avoid initial issuance.

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: ReferenceGrant
metadata: {name: apps, namespace: security}
spec:
  from:
    - {group: gateway.networking.k8s.io, kind: Gateway, namespace: chomage-ingress}
  to:
    - {group: "", kind: Secret, name: apps-tls}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata: {name: read-apps-tls, namespace: security}
rules:
  - apiGroups: [""]
    resources: [secrets]
    resourceNames: [apps-tls]
    verbs: [get]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata: {name: read-apps-tls, namespace: security}
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: Role, name: read-apps-tls}
subjects:
  - {kind: ServiceAccount, name: ingress, namespace: chomage-ingress}
```

## Operations

Reserve TCP 80 and 443 on the selected addresses. Overlapping Edges share
listeners only on the same node, address and port. The controller uses
fresh Edge observations and EndpointSlices. Envoy receives per-node
CDS, LDS and SDS snapshots over TLS. A disconnected Envoy retains its
last accepted configuration until reconnection or restart. Idle nodes
receive empty snapshots. The chart value `concurrency` defaults to two.

Use a trusted cluster. Restrict HTTPRoute writers across namespaces to
operators allowed to publish names and request certificates for all managed
zones. Protect the privileged `chomage-ingress` namespace, its service
accounts and the `ingress.chomage.dev/managed` ownership label. Envoy
uses a projected token with a dedicated audience. Kubernetes TokenReview
must report the bound Pod's node name. Only the controller reads TLS
Secrets in the infrastructure namespace. Helm reuses the xDS server
certificate on upgrade. Rotate the xds-server Secret and roll both
workloads with the updated trust bundle before its ten-year expiry.

```sh
kubectl -n chomage-ingress get gateway internet -o yaml
kubectl -n apps get httproute web -o yaml
kubectl -n chomage-ingress logs deployment/ingress
```

Gateway Programmed tracks configuration acknowledgements from connected
proxies on resolved members. Check HTTPRoute Accepted, ResolvedRefs,
DNSReady and TLSReady separately. Missing optional APIs affect the
corresponding route conditions. Removing a route withdraws its managed
requests. DNS retains provider records on binding deletion. Check them
and any retained TLS Secrets before reusing an address or removing Ingress.

## Verification

```sh
helm lint applications/ingress/chart --strict --set image=ingress:test
go test ./applications/ingress ./cmd/chomage
ENVOY_BIN=/path/to/envoy go test ./applications/ingress -run TestEnvoy -count=1
```

The optional test runs the chart bootstrap against a local xDS server and
a simulated TokenReview. It requires Helm and free loopback ports 80 and 443.
