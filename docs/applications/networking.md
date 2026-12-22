# Networking

A [Network](../resources/networking/network.md) connects your machines and devices over [WireGuard](../integrations/wireguard.md). Each [NetworkMember](../resources/networking/network-member.md) gives a device an address on that network. [ClusterAccess](../resources/networking/cluster-access.md) lets a member of the management network reach the cluster APIs.

Run `chomage` to apply network changes to your machines. The Network controller compares each declared network with the configuration the CLI last verified on the machines. If you add a NetworkMember to the management network, the controller reports that you need to run `chomage` to apply and verify the new configuration.
