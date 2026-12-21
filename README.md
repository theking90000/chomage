<h1 align="center">
  <a href="https://chomage.dev/">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="website/public/images/social/chomage-dark.png">
      <img src="website/public/images/social/chomage.png" width="100%" alt="Chomage · Your stack, in sync.">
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

<h3 align="center">Your entire infrastructure in one private Git repository</h3>

Describe your servers, networks and applications in plain YAML.

Chomage sets up a complete Kubernetes cluster on your own servers and continuously deploys your applications from Git.

## Chomage components

<img align="right" width="32%" src="website/public/images/network/diorama.webp" alt="A home network linked to rented servers in Paris and Berlin.">

- **[Talos Linux](infrastructure/machines/debian/README.md)**, a minimal OS built for Kubernetes, replaces Debian 13 on KVM guests.
- **[WireGuard](docs/resources/network-member.md)** connects servers and laptops over an encrypted private network.
- **[Chomage operator](docs/gitops.md#ownership)** keeps HelmReleases in sync with your YAML and flags changes that need the CLI.
- **[Chomage CLI](docs/ownership.md)** handles privileged cluster operations and configures networking on physical and virtual Talos machines.
- **[Age encryption](docs/resources/key.md)** protects credentials in Git while your master key stays outside the cluster.
- **[Flux and Helm](docs/gitops.md)** provide GitOps by default, deploying apps from the main branch and correcting drift.

App deployments and [automatic updates](docs/resources/update-policy.md) can continue while your laptop is offline.

## Recover access from Git

On a new laptop, **a trusted checkout and one master password** unlock your SSH, WireGuard, Talos and Kubernetes credentials offline.

Keep provider access and application backups separate. [Read the recovery guide](docs/recovery.md).
