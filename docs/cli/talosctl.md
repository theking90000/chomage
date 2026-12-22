# Inspect a machine

With `talosctl` on your `PATH`, run Talos commands from your instance checkout using `chomage talosctl`. The CLI supplies the administrator credentials for the [Talos API](../components/talos-linux.md).

To check the Talos version on [`beacon`](../resources/network-member.md#example), use its address on the management network.

```sh
chomage talosctl --nodes 10.68.0.1 version
```

The CLI connects to a reachable control plane over [WireGuard](../components/wireguard.md). The control plane can forward Talos requests to other nodes, even when the Kubernetes API is unavailable.

Since `beacon` is a control plane, you can also ask it which machines participate in etcd.

```sh
chomage talosctl --nodes 10.68.0.1 etcd members
```
