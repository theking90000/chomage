# Export a client configuration

Export client configurations from your trusted instance checkout. **The output contains a private key.** Save it outside the repository. The examples create private files and refuse to overwrite existing ones.

## Connect a device to WireGuard

Run `chomage create networkmember` and name the [NetworkMember](../resources/networking/network-member.md#example) `laptop`. Leave the Machine blank, or enter `-` if the CLI suggests a machine. Run [`chomage`](reconcile.md) to configure the cluster machines, then export the laptop’s configuration.

```sh
(umask 077; set -C; chomage export wireguard laptop > "$HOME/laptop.conf")
```

Transfer the file securely to the laptop and import it into WireGuard. Export a fresh configuration when the device’s peers, routes or keys change.

## Give someone access to Kubernetes

To let Alice use Kubernetes from her laptop, apply both grants before you export her kubeconfig.

1. Run `chomage create clusteraccess` to let `laptop` [reach the Kubernetes API](../resources/networking/cluster-access.md#example).
2. Run `chomage create kubernetesaccess` to declare [Alice’s permissions](../resources/core/kubernetes-access.md#example). Name the grant `alice`.
3. Run `chomage` to apply the grants.

```sh
(umask 077; set -C; chomage export kubeconfig alice > "$HOME/alice.kubeconfig")
```

The CLI verifies the live grant before issuing the kubeconfig. Send the file securely to Alice. Her certificate is valid for up to 24 hours. To renew it, export a new kubeconfig to a new file.
