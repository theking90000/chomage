# Ingress

Ingress routes traffic from [Edge](../edge/README.md) addresses to Kubernetes Services. A route selects the Edge where clients connect and the Service that receives traffic.

| Client traffic | Declaration | TLS handling |
| --- | --- | --- |
| Web requests | [HTTPRoute](http-route.md) | Automatic HTTPS by default |
| Encrypted streams selected by server name | [TLSRoute](tls-route.md) | Backend certificate |
| Other TCP connections | [TCPRoute](tcp-route.md) | Backend protocol |
| Datagrams | [UDPRoute](udp-route.md) | Backend protocol |

**The default firewall policy exposes listeners to all IPv4 sources.** For a private installation, configure [allowed sources](#allow-traffic-on-talos) before publishing.

## Installation

```sh
chomage add ingress
```

Use the [official repository and chart digest](../README.md#declare-a-package-in-yaml) for the YAML alternative.

```yaml package
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: ingress
spec:
  repositoryRef: {name: official}
  chart: ingress
  digest: "sha256:<64 hexadecimal characters>"
```

Use one installation per cluster. The Package includes Gateway API v1.6.2 route definitions. Check compatibility with existing definitions before installing. The optional `spec.values.envoyImage` defaults to `envoyproxy/envoy:v1.37.2` and `concurrency` to 2.

Reserve the listener ports on the addresses you plan to expose.
Restrict route writers to operators trusted to publish names and
request certificates for all managed zones. Protect the privileged
`chomage-ingress` namespace and its service accounts.

## Allow traffic on Talos

Ingress can maintain [FirewallRules](../../resources/networking.chomage.dev/firewall-rule.md)
for the IPv4 listeners it sends to Envoy. The [operator](../../distributions.md#inside-kubernetes)
applies these rules to Talos.

**Ingress allows public IPv4 traffic by default.** Omitting
`spec.values.firewallSources` uses `["0.0.0.0/0"]` on new installs and
upgrades. This opens the selected ports on all IPv4 addresses of every
serving machine.

For private access, set the allowed networks in the Ingress Package before
installing or upgrading. For example, to allow clients in `10.0.0.0/8` only,
use the following values.

```yaml
spec:
  values:
    firewallSources:
      - 10.0.0.0/8
```

The source list applies to every Edge. Set `firewallSources: []` to disable
automatic rules and manage access separately.

Rules cover the selected TCP and UDP listeners across all Edges on a machine. HTTP uses TCP 80 by default, including redirects. Automatic HTTPS adds TCP 443 when a certificate is available. Independent rules can also grant access.

## Listener conflicts

TCP 2379, 2380, 6443, 10250, 50000 and 50001 and UDP 4789 are reserved for the host. HTTP and HTTPS take precedence over TLS passthrough, then raw TCP. Within a kind the oldest route wins, with namespace and name breaking ties. A port conflict on any member rejects the entire conflicting transport route with `PortConflict`.

## Expose a Service

1. Declare an [Edge](../edge/edge.md) named `internet` using addresses on
   your nodes. Reference the Edge directly in the HTTPRoute. For older
   installations, [migrate Gateway parents](gateway.md) before upgrading.
2. For the default setup, configure [DNS](../dns/README.md) for your
   public zone and install [Certs](../certs/README.md). To share an existing
   certificate, authorize the Secret with a [ReferenceGrant](reference-grant.md)
   before creating the route.
3. Commit the [HTTPRoute example](http-route.md) after replacing the
   hostname, Service name, namespace and port with your own.

Ingress requests a [DNSBinding](../dns/dns-binding.md) that follows the
Edge and a [Certificate](../certs/certificate.md) for each uncovered name.
HTTP redirects to HTTPS by default. You can also use
[external DNS or HTTP only](http-route.md#dns-and-https).

[HTTPRoute conditions](http-route.md#check-the-route) describe routing readiness. Provider firewalls and upstream routers can still block access. A disconnected proxy retains its last configuration until it reconnects or restarts.

## Remove

Remove the route from Git. When Flux prunes the route, Ingress
withdraws automatic requests that no other route needs. [DNS retains published
records](../dns/dns-binding.md#ownership) when bindings disappear. Check
those records before reusing an address.

Ingress withdraws the corresponding firewall grants as the last IPv4 listeners disappear.
To withdraw all automatic rules, set `spec.values.firewallSources: []`.
Check that the rules disappear while the original machines are reachable.
Remove independent rules separately if they are no longer needed.
