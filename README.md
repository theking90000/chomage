<h1 align="center">
  <a href="https://chomage.dev/"><img src="website/public/images/social/chomage.png" width="640" alt="Chomage — Your stack, in sync."></a>
</h1>

**Chomage manages self-hosted servers, WireGuard networks and Kubernetes apps from one private Git repository.** Describe a rented server and a worker at home in ordinary YAML. The CLI replaces Debian with Talos Linux on each KVM guest and brings up Kubernetes over the private network.

Close your laptop and Flux keeps deploying changes from Git. Lose the laptop and you can recover administrative access with **a trusted checkout and one master password**.

[Get started](#start) · [Resource reference](docs/resources/README.md) · [Architecture](docs/architecture.md) · [Recovery](docs/recovery.md) · [chomage.dev](https://chomage.dev/)

## From a commit to an HTTP response

Flux reads Chomage resources directly from `main` in your private repository. You choose the directory layout. A resource's kind and name identify it wherever you put its `.yaml` file.

Try a small internal web service. This example assumes a worker is available and the cluster can pull the [HTTP chart](applications/catalog/http/chart/) from the approved `chomage` registry.

**`apps/welcome.yaml`**

```yaml
apiVersion: chomage.dev/v1
kind: Application
metadata:
  name: welcome
spec:
  package:
    registry: chomage
    name: charts/http
  version: 1.0.0
  values:
    message: Hello from the homelab
```

Push the file to `main`. Chomage's [Application controller](applications/chomage/operator/application.go) creates a HelmRelease, Flux installs the chart and Kubernetes starts a BusyBox web server. From another Pod in the same namespace, `http://welcome/message.txt` returns `Hello from the homelab`.

Change `message` and push again. Flux updates the ConfigMap. Once Kubernetes refreshes the mounted file, the same URL serves the new text without a Pod restart.

For an exact build of an OCI chart, [pin its digest](docs/resources/application.md#pins-and-updates). With an [UpdatePolicy](docs/resources/update-policy.md), the updater can report new releases or, when authorized, ask the editor to commit the new version and digest to Git.

## A home server behind NAT

<img align="right" width="34%" src="website/public/images/network/diorama.webp" alt="A home network behind a firewall connected to rented servers in Paris and Berlin.">

Run the control plane on a rented server with a reachable WireGuard UDP port. For the worker at home, declare a private address and omit the endpoint. The worker initiates the tunnel, so you can leave inbound ports closed at home.

A [NetworkMember](docs/resources/network-member.md) gives a machine its address. A separate [ClusterMember](docs/resources/cluster-member.md) gives it a Kubernetes role. A laptop can join the same network without becoming a node.

If both the laptop and worker can only connect outbound, set `relay: true` on the rented server's membership. Only use a [relay](infrastructure/networking/README.md#example-with-a-single-reachable-relay) you trust. It can read the traffic it forwards inside the tunnel.

## When is a push enough?

**Push to deploy an app.** Once the registry and workload group are approved, the cluster [keeps the release in sync](docs/gitops.md#ownership). Removing the Application from Git tells Flux to uninstall it. Chomage retains the namespace.

**Run the CLI to change machines, networking or trust.** Adding a node, changing peers, approving a registry or creating a workload group requires a trusted workstation. Review `chomage --plan`, then run `chomage`. Removing a grant from Git leaves access in place until the CLI revokes it.

The CLI checks your clean checkout against remote `main` and reads live state before applying changes. The [in-cluster controllers](docs/ownership.md) never receive the master password or Talos administrator credentials.

> [!IMPORTANT]
> Apps share a namespace by default. [Choose placement](docs/resources/application.md#workload-identity) before installing. Only group charts you trust with each other's Secrets and storage.

## Start

You can test recovery before provisioning a server. Start in this source checkout on Linux with Git, Make and Go 1.26.5 or later. Have the URL of an empty private Git repository ready.

```sh
make build
export PATH="$PWD/bin:$PATH"
chomage init ../workshop --no-push
cd ../workshop
chomage --validate
chomage recovery check
```

Approve the diff to create a local commit with the cluster settings, default registry and encrypted [Keys](docs/resources/key.md). The last two commands validate the YAML and verify the credentials offline. Keep the master password outside Git.

Before editing the instance, [finish publishing it](infrastructure/bootstrap/scaffold/README.md) with `chomage init --resume`. Then [select a platform release](docs/gitops.md#registry) and follow the [first installation guide](infrastructure/bootstrap/installation/README.md).

> [!WARNING]
> The [Debian installer](infrastructure/machines/debian/README.md) requires a fresh Debian 13 KVM guest. Bare-metal installation is unsupported. Approving disk erasure replaces Debian and can destroy all data on the selected disk. Verify the SSH fingerprint, target disk, backups and provider recovery access first.

## On a replacement workstation

Clone a trusted copy of the instance and run `chomage recovery check`. The master password unlocks the encrypted SSH and WireGuard keys and the Talos and Kubernetes signers. The CLI can issue fresh client credentials without your old kubeconfig or a running cluster.

Keep independent access to your Git host, server provider and registry, and retain the pinned artifacts. **Back up application data and persistent volumes separately.** The [recovery guide](docs/recovery.md) covers restoring access and replacing a failed control plane.
