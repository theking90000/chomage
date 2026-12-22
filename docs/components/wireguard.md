# WireGuard

[WireGuard](https://www.wireguard.com/) encrypts traffic between machines across sites. The nodes in your [Cluster](../resources/cluster.md) communicate over a WireGuard [Network](../resources/network.md). Your workstation uses the same network to reach the control plane during installation and [recovery](../recovery.md).

## Connecting peers

In the [`backbone` example](../resources/network-member.md#example), Alice’s laptop initiates a connection to the public endpoint of `beacon`. The two devices can then reach each other at their addresses on `backbone`. Two devices that can only initiate connections need a [trusted relay](../resources/network-member.md#endpoint-and-relay-selection) to communicate.

Run `chomage` to apply and verify the WireGuard configuration on the cluster machines through [Talos Linux](talos-linux.md). For Alice’s laptop, [export the configuration](../../infrastructure/networking/README.md#export-a-client-configuration) and install it on the device.

## Accessing the cluster

Alice can join `backbone` without making her laptop a cluster node. [ClusterAccess](../resources/cluster-access.md#example) lets her reach the Kubernetes API from the laptop. [KubernetesAccess](../resources/kubernetes-access.md#example) determines what she can do once she authenticates.
