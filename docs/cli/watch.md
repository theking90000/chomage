# Switch WireGuard relays automatically

When two peers can only initiate connections, they communicate through a [relay](../resources/network-member.md#endpoint-and-relay-selection). If you’ve authorized at least two relays, `chomage watch` can switch between them when traffic stops getting through.

The watcher checks connectivity and can change live WireGuard routes while it runs. It leaves your declarations in Git unchanged.

## Watch cluster machines

Run the watcher from the private checkout on a trusted host outside Kubernetes. All relays must be cluster members. Install `kubectl-1.37` on the trusted host and [set up the probes](../../infrastructure/networking/README.md#watching-managed-peers) on the outbound nodes first.

This example watches `backbone` using probes in the `relay-monitor` namespace.

```sh
chomage watch relays backbone --probe-namespace relay-monitor
```

## Watch an external Linux device

Install `wireguard-tools` and `iputils` on the device. [Export the device’s configuration](export.md#connect-a-device-to-wireguard) and bring up its WireGuard interface. Keep the file private and run the watcher on the device with permission to configure that interface.

```sh
chomage watch wireguard wg0 /etc/wireguard/wg0.conf
```

The [external watcher](../../infrastructure/networking/README.md#watching-an-external-linux-peer) uses the relays authorized in the export. After changing keys, routes or relay permissions, restart the interface and watcher with a fresh export.
