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
  <a href="docs/README.md">Documentation</a> ·
  <a href="docs/cli/install.md">Installation guide</a> ·
  <a href="docs/cli/README.md">CLI</a> ·
  <a href="docs/resources/README.md">YAML reference</a> ·
  <a href="docs/components/README.md">Components</a> ·
  <a href="LICENSE">Apache 2.0</a> ·
  <a href="https://chomage.dev/">chomage.dev</a>
</p>

<h3 align="center">Your entire infrastructure in one private Git repository</h3>

Chomage is a GitOps tool that continuously reconciles your infrastructure with the state defined in your repository. The same declarative model governs machine enrollment, secure networking and the lifecycle of your applications.

## [Chomage components](docs/components/README.md)

<img align="right" width="32%" src="website/public/images/network/diorama.webp" alt="A home network linked to rented servers in Paris and Berlin.">

- **[Talos Linux](docs/components/talos-linux.md)** as the Kubernetes OS.
- **[WireGuard](docs/components/wireguard.md)** to securely connect machines across sites.
- **[Chomage operator](docs/components/operator.md)** to continuously reconcile Applications, Permissions and Networks.
- **[Chomage CLI](docs/cli/README.md)** to apply privileged changes on demand.
- **[Age encryption](docs/resources/key.md)** to protect credentials in Git.
- **[Flux](docs/components/flux.md)** to apply declarations from Git and manage releases with Helm.

## Chomage Features

- **[Git hosting](docs/cli/init.md)** Keep your declarations in a private repository accessible over SSH.
- **[Access recovery](docs/cli/recovery-check.md)** Recover your credentials on a new workstation with a trusted copy of your repository and your master password.
- **[Application deployment](docs/resources/application.md)** Deploy Helm charts from approved OCI registries with [namespace-scoped permissions](docs/resources/application.md#chart-requirements).
- **[Automatic updates](docs/resources/update-policy.md)** Choose which application releases to follow and whether to apply updates automatically.
- **[Access control](docs/resources/kubernetes-access.md)** Grant access to Kubernetes resources or let [applications edit declarations](docs/resources/permission.md) in Git.

## In other words, Chomage is…

- **Guided by the [GitOps](https://opengitops.dev/) philosophy**, with a declarative, versioned model that is automatically pulled and continuously reconciled.
- **Built by composing existing tools**, with the aim of letting new behavior emerge from their interactions.
- **Contributing a [unified declarative model](docs/resources/README.md)** for the components of your infrastructure.
