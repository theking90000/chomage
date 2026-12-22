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

### Your entire infrastructure in one private Git repository

Chomage is a GitOps tool for declarative infrastructure management. You define the desired state in plain YAML.

Run the CLI to enroll machines and configure encrypted WireGuard networks. Chomage and Flux continuously reconcile your Kubernetes applications with the state declared in Git.

## Chomage components

<img align="right" width="32%" src="website/public/images/network/diorama.webp" alt="A home network linked to rented servers in Paris and Berlin.">

- **[Talos Linux](infrastructure/machines/debian/README.md)**, a minimal OS built for Kubernetes, replaces Debian 13 on KVM guests.
- **[WireGuard](docs/resources/network-member.md)** connects servers and laptops over an encrypted private network.
- **[Chomage operator](docs/gitops.md#ownership)** keeps HelmReleases in sync with your YAML and flags changes that need the CLI.
- **[Chomage CLI](docs/ownership.md)** handles privileged cluster operations and configures networking on physical and virtual Talos machines.
- **[Age encryption](docs/resources/key.md)** protects credentials in Git while your master key stays outside the cluster.
- **[Flux and Helm](docs/gitops.md)** provide GitOps by default, deploying apps from the main branch and correcting drift.

## What you can do with Chomage

- **[Choose your Git host](infrastructure/bootstrap/scaffold/README.md)** for your YAML and encrypted keys. Use GitHub or another provider with SSH deploy keys.
- **[Recover access offline](docs/recovery.md)** on a new laptop with a trusted checkout and one master password. Keep provider access and application backups separate.
- **[Deploy Helm charts](docs/resources/application.md)** from approved OCI registries. The catalog includes a [small HTTP service](applications/catalog/http/chart/) as an example.
- **[Configure app integrations](docs/resources/application.md#spec)** through Helm values when a chart supports authentication, storage, dashboards or metrics.
- **[Control updates per app](docs/resources/update-policy.md)** by pinning a release, reviewing available versions or automating patch updates.
- **[Limit cluster access](docs/resources/kubernetes-access.md)** to specific namespaces, independently of which devices can [reach the API](docs/resources/cluster-access.md).
