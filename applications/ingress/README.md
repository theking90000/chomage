# Ingress

Run `chomage add ingress` once per cluster. The package supplies the
ReferenceGrant, HTTPRoute, TCPRoute, UDPRoute and TLSRoute definitions from the standard
[Gateway API v1.6.2 bundle](https://github.com/kubernetes-sigs/gateway-api/tree/v1.6.2/config/crd/standard),
a controller and one Envoy per Linux node. Helm keeps existing CRDs.
Check compatibility before installing alongside another Gateway implementation.

Edge, DNS and Certs are independent packages. The controller retries failed
watches and reads the inventory again every ten seconds. Readiness checks
the xDS port. A missing Edge API blocks reconciliation without preventing
installation or withdrawing the last snapshot. Routes select one cluster-scoped Edge by group, kind and name. Omit the
parent namespace. Migrate Gateway parents before switching controllers.
Helm retains previously installed CRDs. Removing the old GatewayClass can
garbage collect its managed resources before they are recreated.

## Talos firewall

By default, Ingress uses `firewallSources: ["0.0.0.0/0"]` to allow public
access to the selected listener ports on all IPv4 addresses of each serving
machine. Set `spec.values.firewallSources` on the Ingress Package to
narrower IPv4 CIDRs for private access or `[]` to withdraw automatic
rules. Ingress waits for Envoy on each machine to acknowledge the current
snapshot before opening new ports or widening source access. Pending or
disconnected proxies keep only existing ports still requested. Withdrawals
do not wait for acknowledgement. Reserve each port on all machine addresses,
since Envoy may listen on only a subset. The operator owns Talos access and cleanup. See the
[setup and verification guide](../../docs/applications/ingress/README.md#allow-traffic-on-talos).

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
    - group: edge.chomage.dev
      kind: Edge
      name: internet
  hostnames: [www.example.com]
  rules:
    - backendRefs:
        - name: web
          port: 80
```

Ingress requests a DNSBinding following the Edge for each hostname and
looks for a covering Chomage Certificate. The HTTP port (parentRefs.port, default 80) redirects to HTTPS. Port 443 requires a current
Certificate and a matching TLS Secret. For external DNS, set the HTTPRoute
annotation `ingress.chomage.dev/dns: "false"`. Automatic HTTPS still needs
DNS-01 through Certs. For HTTP only, set `ingress.chomage.dev/https: "false"`.

This implementation supports one Edge per route, explicit hostnames
(including leftmost wildcards), HTTP request matches and weighted
TCP Service references with numeric Service ports. A Service in another
namespace requires a ReferenceGrant in that namespace. An idle Edge opens no ports.
Unsupported matches or filters prevent backend routing.
If a backend cannot be resolved, its share of traffic receives HTTP 500.
Other backends keep their weights and unrelated paths continue routing.
Use Service `internalTrafficPolicy: Local` to restrict forwarding to ready
endpoints on the receiving node. Schedule the workload independently.

## Expose a TCP or UDP Service

Install the bundled v1 CRDs before upgrading an existing release. Helm
skips CRD installation during upgrades. A missing route API only disables
that route kind. Temporary list failures preserve the last snapshot.
Revoking a Service grant also restricts firewall rules during Edge outages. Grant route write access only to
trusted operators. An automatic firewall rule exposes a port on every
IPv4 address of the machine, even where another process is listening.

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: TCPRoute
metadata: {name: database, namespace: apps}
spec:
  parentRefs:
    - {group: edge.chomage.dev, kind: Edge, name: office, port: 15432}
  rules:
    - backendRefs: [{name: database, port: 5432}]
```

Use UDPRoute for a UDP Service. Specify one Edge port and one numeric
Service backend. A cross-namespace ReferenceGrant must match the route
kind. TCP and UDP can share a number. Reserve TCP 2379, 2380, 6443,
10250, 50000, 50001 and UDP 4789 for the host. HTTP and HTTPS have
priority, followed by TLS passthrough and raw TCP. Within a kind the oldest route wins,
then namespace/name. A conflict on any member rejects the whole route.
Check Accepted, ResolvedRefs and Programmed on the route.

## Pass TLS through to a Service

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: TLSRoute
metadata: {name: mqtt, namespace: apps}
spec:
  parentRefs:
    - {group: edge.chomage.dev, kind: Edge, name: internet, port: 443}
  hostnames: [mqtt.example.com]
  rules:
    - backendRefs: [{name: mqtt, port: 8883}]
```

TLSRoute selects one TCP Service using SNI. Specify at least one hostname.
The listener port defaults to 443. HTTPS and passthrough can share a
socket when their SNI names do not overlap. Overlapping wildcard claims
are rejected. Ingress requests DNS by default. Set the annotation
`ingress.chomage.dev/dns: "false"` for external DNS. The backend handles
the handshake and supplies the certificate.

HTTPRoute and TLSRoute declarations for the same hostname must agree on
the Edge and DNS automation across ports. HTTP claims are evaluated first.
Ingress requests DNS only for a resolved, authorized backend or an HTTP
redirect. A valid route can keep a shared binding when another route loses
its grant. Removing a binding does not delete records at the DNS provider.

## Share a hostname

HTTPRoutes in any namespace can serve the same hostname when they select
the same Edge and agree on DNS and HTTPS. Both settings default to enabled.
For example, two routes can match `/git/prod` and `/git/dev` on
`hooks.example.com` and rewrite each path to a different webhook. They
share one DNSBinding, certificate selection and HTTPS listener. Each route
keeps its own filters, backend permissions and ResolvedRefs condition.

The oldest valid route sets the Edge, DNS and HTTPS settings and HTTP port. A missing Edge keeps its claim.
A conflicting route gets `Accepted=False` with reason
`HostnameConflict` for the whole route, including any other hostnames.
Ingress evaluates matches across all compatible routes. Exact paths win,
followed by longer non-root prefixes, regular expressions and the root
fallback. Method, header and query specificity break further ties, then
creation time, namespace/name and rule order.

For identical request matches on the same hostname, only the first rule
wins. The comparison includes the path type, method, headers and query
parameters. A route that loses every match across all its hostnames gets
`Accepted=False` with reason `MatchConflict`. Other matches on a partially
overlapping route remain active. Each pass recomputes the winners from
the current declarations.

Before upgrading, review routes previously rejected for hostname conflicts.
A compatible route can now serve traffic, including a more specific path
under an existing prefix. Trust all route writers for the domains they
can reach.

## Share a certificate

Keep independent Certificates in an application or security namespace.
The example below shares a single Certificate for `app1.example.com` and
`app2.example.com`. Apply the permissions below before creating routes.

```yaml
apiVersion: certs.chomage.dev/v1
kind: Certificate
metadata:
  name: apps
  namespace: security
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
request once the proxies acknowledge the new
configuration. Removing the shared declaration restores automatic requests
and can interrupt HTTPS during issuance. Each participating node receives
the shared private key, including nodes on different Edges.

### Authorize Ingress

Create both permissions in `security`. The ReferenceGrant allows ServiceAccounts from the Ingress namespace. The Role
and binding allow the controller to read just the named Secret. Install the
permissions and Certificate before the routes to avoid initial issuance.

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: ReferenceGrant
metadata: {name: apps, namespace: security}
spec:
  from:
    - {group: "", kind: ServiceAccount, namespace: chomage-ingress}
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

Reserve the selected HTTP ports and TCP 443 on the selected addresses. Only the Envoy container
runs as UID 0 with all capabilities dropped except `NET_BIND_SERVICE`.
The controller runs as a non-root user. After Envoy rejects a configuration,
the controller waits five seconds before retrying on that stream.

Overlapping Edges share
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
kubectl get edge internet -o yaml
kubectl -n apps get httproute web -o yaml
kubectl -n chomage-ingress logs deployment/ingress
```

Route Programmed tracks configuration acknowledgements from connected
proxies on resolved members. Check HTTPRoute Accepted, ResolvedRefs,
DNSReady and TLSReady separately. Missing optional APIs affect the
corresponding route conditions. Removing one route preserves the hostname
while other compatible routes remain. Removing the last route withdraws
the managed DNS and certificate requests. DNS retains provider records
on binding deletion. Check them
and any retained TLS Secrets before reusing an address or removing Ingress.

## Removal

Helm removes the `chomage-ingress` ClusterRole on uninstall. Kubernetes garbage
collects its DNSBindings, automatic Certificates and managed FirewallRules. Helm retains
the `chomage-ingress` namespace to protect independent resources. Review
retained Secrets and the privileged namespace before deleting it.

## Verification

```sh
helm lint applications/ingress/chart --strict --set image=ingress:test
go test ./applications/ingress ./cmd/chomage
ENVOY_BIN=/path/to/envoy go test ./applications/ingress -run TestEnvoy -count=1
```

The optional test runs the chart bootstrap against a local xDS server and
a simulated TokenReview. It requires Helm and free loopback TCP ports 80, 443, 18081 and 18443 and UDP port 18081.
