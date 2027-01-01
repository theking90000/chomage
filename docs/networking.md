# Private networking

WireGuard gives each participant a stable private address. Your computer can reach the cluster through this network without joining Kubernetes. Choose a private IPv4 range distinct from your LAN, VPN, pod and service networks. The CLI accepts a /16 through /30 and defaults to `10.68.0.0/24`.

## Direct connections and relays

An endpoint such as `192.0.2.10:51820` is a reachable address outside the private subnet. The member's address inside the tunnel might be `10.68.0.2`. If a router translates incoming traffic, forward the endpoint's UDP port to the machine.

When one participant has an endpoint, the other can initiate a direct connection. Two outbound-only participants need a reachable member with `relay: true`. For example, a rented server can relay traffic between a laptop and a home server behind carrier-grade NAT.

```text
workstation ──→ rented server ←── home server
10.68.0.1       10.68.0.2         10.68.0.3
                relay
```

In the [NetworkMember](resources/networking.chomage.dev/network-member.md) declarations, give the relay an endpoint and omit it on the outbound-only members. Declare the relay's enrollment on the same management network. Trust the relay with forwarded traffic.

[Export the workstation profile](access.md) again when peers change. Removing a peer can interrupt management access. Review [withdrawal requirements](resources/talos.chomage.dev/talos-enrollment.md#wireguard-updates) first.

## Host firewall

A private connection does not automatically grant access to every service. A [FirewallRule](resources/networking.chomage.dev/firewall-rule.md) allows a source network to reach host ports on one machine. For example, this declaration permits HTTPS from the private subnet.

```yaml
apiVersion: networking.chomage.dev/v1
kind: FirewallRule
metadata:
  name: private-https
spec:
  machine: node01
  protocol: tcp
  ports: [443]
  sources: [10.68.0.0/24]
```

The grant covers all IPv4 addresses of the destination. Other grants can allow additional sources. A [FirewallPolicy](resources/networking.chomage.dev/firewall-policy.md) follows node or pod labels instead of fixed addresses. The [operator](distributions.md#inside-kubernetes) applies both. Existing rules remain on Talos if the operator stops.
