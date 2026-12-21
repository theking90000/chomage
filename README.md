<h1 align="center">
  <a href="https://chomage.dev/"><img src="website/public/images/social/chomage.png" width="600" alt="Chomage — Your stack, in sync."></a>
</h1>

**Chomage turns home and rented servers into one Kubernetes cluster.** One private Git repository holds your [encrypted keys](docs/resources/key.md) and plain YAML describing your machines, networks and apps.

<a name="start"></a>

[Installation guide](infrastructure/bootstrap/installation/README.md) · [YAML reference](docs/resources/README.md) · [Architecture](docs/architecture.md) · [chomage.dev](https://chomage.dev/)

## From servers to apps

<img align="right" width="32%" src="website/public/images/network/diorama.webp" alt="A home network linked to rented servers in Paris and Berlin.">

- **[Talos Linux](infrastructure/machines/debian/README.md)** — Replace Debian 13 on KVM guests and bring up Kubernetes.
- **[WireGuard](docs/resources/network-member.md)** — Connect servers and laptops with private IPs, routes and optional relays.
- **[Flux and Helm](docs/gitops.md)** — Deploy apps from Git and automatically correct drift.
- **[Updates](docs/resources/update-policy.md)** — Pin chart versions and digests, track releases or automate upgrades per app.

The [CLI](docs/ownership.md) handles privileged changes. The cluster keeps apps in sync while your laptop is offline.

## Recover access from Git

On a new laptop, **a trusted checkout and one master password** unlock your SSH, WireGuard, Talos and Kubernetes credentials offline.

Keep provider access and application backups separate. [Read the recovery guide](docs/recovery.md).
