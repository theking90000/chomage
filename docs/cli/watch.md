# Switch WireGuard relays automatically

When two peers can only initiate connections, they communicate through a [relay](../resources/networking/network-member.md#endpoint-and-relay-selection). If you’ve authorized at least two relays, `chomage watch` can switch between them when traffic stops getting through.

The watchers can change live WireGuard routes while they run. They leave Git unchanged. Keep the clocks synchronized and allow ICMP echo between peers over WireGuard so the watchers can test connectivity.

## Watch cluster machines

Run the watcher on a trusted host outside Kubernetes with the private checkout, master password and `kubectl-1.37`. All relays must be cluster members. Keep an independent route to Git and the control plane.

1. Review the [probe DaemonSet](../../infrastructure/networking/relay-probe.yaml). It uses host networking and `NET_RAW`, which allows raw packets. Use a dedicated namespace where only trusted administrators can run workloads.
2. Label each participating outbound node `chomage.dev/relay-probe=true`. Install the DaemonSet in that namespace and verify that the probes can reach the other peers in both directions. The CLI leaves probe installation, admission and firewall policy to you.
3. Start the watcher from the instance checkout. This example uses `backbone` and the `relay-monitor` namespace.

```sh
chomage watch relays backbone --probe-namespace relay-monitor
```

The watcher checks the probes and the routes in use. Before changing a machine, it verifies the published revision and the machine’s identity. It checks the resulting routes and tests connectivity again. If it loses access to the API, probes or required evidence, it reports unknown and stops making changes until it can verify them again.

## Watch an external Linux device

Install `wireguard-tools` and `iputils`. [Export the device’s configuration](export.md#connect-a-device-to-wireguard) and bring up its WireGuard interface. Keep the export private (mode `0600`) and run the watcher on the device with permission to configure that interface.

```sh
chomage watch wireguard wg0 /etc/wireguard/wg0.conf
```

The watcher uses the relays authorized in the export. If any indirect peer replies, it keeps the current relay and lists the unanswered addresses. When all are silent, it checks a candidate relay before moving the indirect routes. It stops if the live keys or routes no longer match an authorized configuration.

After changing keys, routes or relay permissions, restart the interface and watcher with a fresh export.
