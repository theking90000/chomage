# Networking

The CLI configures [WireGuard](../integrations/wireguard.md) on your machines from the [Networks](../resources/networking/network.md) and [NetworkMembers](../resources/networking/network-member.md) in your repository. [ClusterAccess](../resources/networking/cluster-access.md) lets a member of the management network reach the cluster APIs.

The [Chomage operator](core.md) compares each declared network with the configuration the CLI last verified on the machines. If you add a [NetworkMember](../resources/networking/network-member.md) to the management network, the operator reports that you need to run `chomage` to apply and verify the new configuration.
