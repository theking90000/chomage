# Ingress

Ingress routes HTTP and HTTPS traffic from [Edge](../edge/README.md)
addresses to Kubernetes Services. You declare an [HTTPRoute](http-route.md)
in the application's namespace. Ingress configures Envoy on the nodes
that serve the selected Edge.

## Install

Run `chomage add ingress` once per cluster, review the new
[Package](../../resources/packages.chomage.dev/package.md) and push the
commit. The Package installs the controller, one host-networked Envoy per
Linux node and four standard Gateway API v1.6.2 resource definitions.
Helm keeps existing definitions. Check their compatibility if you already
use another Gateway implementation.

Reserve TCP ports 80 and 443 on the addresses you plan to expose.
On Talos, allow these ports on each serving machine with a
[FirewallRule](../../resources/networking.chomage.dev/firewall-rule.md).
Restrict HTTPRoute writers to operators trusted to publish names and
request certificates for all managed zones. Protect the privileged
`chomage-ingress` namespace and its service accounts.

## Expose a Service

1. Declare an [Edge](../edge/edge.md) named `internet` using addresses on
   your nodes. Ingress creates a [Gateway](gateway.md) of the same name
   in `chomage-ingress` using [GatewayClass](gateway-class.md) `chomage`.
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

## Verify

```sh
kubectl -n chomage-ingress get deployment ingress
kubectl -n chomage-ingress get daemonset envoy
kubectl -n chomage-ingress get gateway internet -o yaml
kubectl -n apps get httproute web -o yaml
curl -I https://www.example.com/
```

The controller can start before Edge is installed. Its readiness probe
checks the configuration port. Check the Gateway's `Programmed` condition
and the HTTPRoute conditions to verify routing. A disconnected Envoy
keeps its last configuration until it reconnects or restarts.

## Remove

Delete the live HTTPRoute to withdraw its automatic requests. Removing
YAML from Git alone can leave resources running. [DNS retains published
records](../dns/dns-binding.md#ownership) when bindings disappear. Check
those records before reusing an address.

Follow the [Package removal instructions](../../resources/packages.chomage.dev/package.md#flux)
to uninstall Ingress. Helm removes the GatewayClass. Kubernetes garbage
collects its Gateways, DNSBindings and automatic Certificates. Helm retains
the namespace and CRDs. Review remaining Secrets and independent resources
before deleting the privileged namespace.
