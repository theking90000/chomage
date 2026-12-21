<h1 align="center">
  <a href="https://chomage.dev/">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="website/public/images/social/chomage-dark.png">
      <img src="website/public/images/social/chomage.png" width="100%" alt="Chomage — Your stack, in sync.">
    </picture>
  </a>
</h1>

<p align="center">
  <a name="start"></a>
  <a href="infrastructure/bootstrap/installation/README.md">Installation guide</a> ·
  <a href="docs/resources/README.md">YAML reference</a> ·
  <a href="docs/architecture.md">Architecture</a> ·
  <a href="https://chomage.dev/">chomage.dev</a>
</p>

**Chomage turns home and rented servers into one Kubernetes cluster.** One private Git repository holds your [encrypted keys](docs/resources/key.md) and plain YAML describing your machines, networks and apps.

## How Chomage works

<img align="right" width="32%" src="website/public/images/network/diorama.webp" alt="A home network linked to rented servers in Paris and Berlin.">

- **[Talos Linux](infrastructure/machines/debian/README.md)** — A minimal OS built for Kubernetes, installed in place of Debian 13 on KVM guests.
- **[WireGuard](docs/resources/network-member.md)** — Encrypted tunnels connect servers and laptops on one private network.
- **[Chomage operator](docs/gitops.md#ownership)** — Keeps HelmReleases in sync with your YAML and flags changes that need the CLI.
- **[Encrypted credentials](docs/resources/key.md)** — Chomage uses age to encrypt credentials in Git. Your master key stays outside the cluster.
- **[GitOps by default](docs/gitops.md)** — Flux watches the main branch, deploys apps with Helm and corrects drift.

The [CLI](docs/ownership.md) handles privileged changes. App deployments and [automatic updates](docs/resources/update-policy.md) can continue while your laptop is offline.

## Recover access from Git

On a new laptop, **a trusted checkout and one master password** unlock your SSH, WireGuard, Talos and Kubernetes credentials offline.

Keep provider access and application backups separate. [Read the recovery guide](docs/recovery.md).
