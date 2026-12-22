# Networking

A [Network](../resources/networking/network.md) connects your machines and devices over [WireGuard](../integrations/wireguard.md). Each [NetworkMember](../resources/networking/network-member.md) gives a device an address on that network. [ClusterAccess](../resources/networking/cluster-access.md) lets a member of the management network reach the cluster APIs.

Run `chomage` to apply network changes to your machines. The [Chomage operator](core.md#networks) checks each network against the configuration the CLI last verified.
