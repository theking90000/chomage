# WireGuard

[WireGuard](https://www.wireguard.com/) authenticates peers and encrypts the traffic between them. Machines on the same [Network](../resources/networking/network.md) can communicate over private addresses even when they’re at different sites.

In the [`backbone` example](../resources/networking/network-member.md#example), Alice’s laptop initiates a connection to the public endpoint of `beacon`. The two devices then use their addresses on `backbone` to communicate. Two peers that can only initiate connections need a [trusted relay](../resources/networking/network-member.md#endpoint-and-relay-selection).

## The management network

The nodes in your [Cluster](../resources/core/cluster.md) use WireGuard to communicate over the management network. [Talos Linux](talos-linux.md) manages the WireGuard interface on each node.

The CLI opens a temporary WireGuard tunnel from your workstation to a control plane. This gives you a way to reach the Talos API during [recovery](../cli/recovery-check.md), even when Kubernetes is unavailable.
