# Talos Linux

[Talos Linux](https://docs.siderolabs.com/talos/v1.14/overview/what-is-talos) is the operating system on each machine in your cluster. It configures the host network and runs the Kubernetes services for that machine’s role.

## Joining the cluster

When you run `chomage`, the CLI builds the Talos configuration from your declarations and what it observes on the machine.

For example, [`beacon`](../resources/machine.md#example) gets its address on `backbone` from its [NetworkMember](../resources/network-member.md#example) and its role as a control plane from its [ClusterMember](../resources/cluster-member.md#example). Talos brings up [WireGuard](wireguard.md) so the Kubernetes services can use that address from the start.

For a [fresh installation on Debian](../../infrastructure/bootstrap/installation/README.md), the CLI verifies the machine’s identity and asks for your approval before erasing the system disk.

## Managing a machine

After installation, the CLI manages the machine through the Talos API. This API runs independently of Kubernetes. If Kubernetes is down, you can still use `chomage talosctl` to inspect a reachable machine. Your Talos administrator credentials stay on your workstation.
