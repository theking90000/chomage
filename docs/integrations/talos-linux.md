# Talos Linux

[Talos Linux](https://docs.siderolabs.com/talos/v1.14/overview/what-is-talos) is the operating system on each machine in your cluster. It manages the host network and runs the Kubernetes services for that machine’s role.

The Chomage CLI translates your declarations into a Talos configuration for each machine. On [`beacon`](../resources/core/machine.md#example), for example, Talos brings up [WireGuard](wireguard.md) with the address you assigned on [`backbone`](../resources/networking/network-member.md#example) and starts the [control plane](../resources/core/cluster-member.md#example).

The Talos API runs independently of Kubernetes. If Kubernetes is down, you can still use [`chomage talosctl`](../cli/talosctl.md) to inspect a reachable machine from your workstation.
