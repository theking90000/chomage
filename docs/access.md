# Administrative access

The CLI can issue access configurations offline using the keys in the committed repository. Check out the intended revision first. Each export writes **a private key** to standard output. Store the files outside Git in a private directory.

## Connect over WireGuard

From the repository root, create a new directory and export the management member selected by `Cluster.spec.accessFrom`.

```sh
umask 077
access=$(mktemp -d)
chomage export wireguard > "$access/workstation.conf"
```

Unlock the identity when prompted. Import the profile into your WireGuard client and activate it to reach the private addresses. Use one device per member. Disconnect this profile before running another client with the same identity.

## Export a kubeconfig

In the same shell, export a Kubernetes administrator configuration and select it for the current session.

```sh
chomage export kubeconfig > "$access/kubeconfig"
export KUBECONFIG="$access/kubeconfig"
```

## Export a Talos configuration

```sh
chomage export talosconfig --duration 12h > "$access/talosconfig"
export TALOSCONFIG="$access/talosconfig"
```

Both admin configurations use the lowest declared control-plane WireGuard IP. Certificates default to seven days and expire no later than their issuing authority. Repeat the export to renew access. Protect WireGuard profiles separately as their keys have no corresponding certificate expiry.
