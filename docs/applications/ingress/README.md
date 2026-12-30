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
Restrict HTTPRoute writers to operators trusted to publish names and
request certificates for all managed zones. Protect the privileged
`chomage-ingress` namespace and its service accounts.

## Allow traffic on Talos

Ingress can maintain [FirewallRules](../../resources/networking.chomage.dev/firewall-rule.md)
for the IPv4 listeners it sends to Envoy. The [operator](../../distributions.md#inside-kubernetes)
applies these rules to Talos. Check that the API is installed with
`kubectl get crd firewallrules.networking.chomage.dev`.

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

Ingress combines all Edges on a machine into one rule, such as
`ingress-freak1` for `freak1`. It allows TCP 80 for HTTP, including
redirects, and adds TCP 443 when Envoy has an HTTPS listener with a
certificate. Removing one Edge keeps the ports that other Edges still need.
Ingress leaves rules created by other writers alone. Resolve any name
collision before enabling automation.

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
kubectl get firewallrules -l ingress.chomage.dev/managed=true
curl -I https://www.example.com/
```

The controller can start before Edge is installed. Its readiness probe
checks the configuration port. Check the Gateway's `Programmed` condition
and the HTTPRoute conditions to verify routing. A disconnected Envoy
keeps its last configuration until it reconnects or restarts.

If automatic access is enabled and connections time out, check that the
FirewallRule reports `ready: true` for the current generation. Test from
outside the cluster and check any router or provider firewall on the path.

## Remove

Remove the HTTPRoute from Git. When Flux prunes the route, Ingress
withdraws automatic requests that no other route needs. [DNS retains published
records](../dns/dns-binding.md#ownership) when bindings disappear. Check
those records before reusing an address.

Ingress withdraws a machine's rule when its last IPv4 listener disappears.
To withdraw all automatic rules, set `spec.values.firewallSources: []`.
Check that the rules disappear while the original machines are reachable.
Remove independent rules separately if they are no longer needed.

Follow the [Package removal instructions](../../resources/packages.chomage.dev/package.md#flux)
to uninstall Ingress. Helm removes the GatewayClass. Kubernetes garbage
collects its Gateways, DNSBindings, automatic Certificates and managed FirewallRules. Helm retains
the namespace and CRDs. Review remaining Secrets and independent resources
before deleting the privileged namespace.
