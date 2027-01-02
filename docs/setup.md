# Getting started

The `chomage` command prepares a Git repository for one cluster. You can inspect the resulting configuration without connecting to a server. The separate `chomage-k8s` command applies a committed configuration to real machines.

## Install the tools

Use Git with your author name and email configured. Place matching `chomage` and `chomage-k8s` executables on your `PATH`. Check [GitHub Releases](https://github.com/theking90000/chomage/releases) for availability. There is currently no published binary release. Until binaries are published, see the [project build instructions](../.github/workstation-tools.md) or inspect the [sample declarations](packages.md) without installing anything.

Check that both commands are available before creating a repository.

```sh
chomage --help
chomage-k8s -h
```

The first lists repository commands and integrations. The second lists the workstation options.

## Describe a cluster

The local example needs no machine. If you include one, use a [Linux machine with kexec support](machines.md). The first machine runs the control plane, which manages the cluster, and can also run applications. **Applying an installation erases the machine’s system disk.**

Start in a new directory outside any existing Git checkout.

```sh
mkdir prod
cd prod
chomage init
```

Accept `prod` as the cluster name and `personal` as the identity. Save the passphrase separately. It unlocks the private keys in the repository.

```text
WireGuard subnet [10.68.0.0/24]
Add the first control plane now? [Y/n]
Declare the in-cluster operator? [y/N]
```

Compare the suggested subnet with your LAN and VPN routes. If you already use addresses in `10.68.0.0/24`, choose a different unused [private range](networking.md). Answer **no** to both questions for a local example. Confirm the proposed commit and decline any publication prompts.

```sh
git show --stat
git ls-files
```

You should see `cluster.yaml`, `identities.yaml` and `network.yaml`. The last file describes the private network and the workstation that will manage the cluster. No server has changed. You can stop here or [explore the declarations](packages.md).

## Apply your changes

For a real installation, first check the [machine requirements](machines.md). From the repository root, run `chomage machine add`, **answer yes to Control plane**, supply the server's SSH details and reachable WireGuard endpoint, and confirm the commit. If you included the first control plane during initialization, skip this command.

**Installing Talos replaces the operating system and erases the system disk.** Back up the machine first. Approving the boot stops services and loads the WireGuard private key into memory on the host. Review the commit, verify the SSH fingerprint independently and check the disk shown before approving installation.

```sh
git show --stat
chomage-k8s
```

The command reads the current commit. Enter your identity passphrase when asked. `Converged` means the workstation completed its checks for that revision. To check management access, [activate the workstation profile](access.md) and connect to the Kubernetes API with the exported kubeconfig. You can also [export Talos credentials](access.md#export-a-talos-configuration) or [enable continuous updates](init-example.md#sync-from-git).
