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
  <a href="docs/integrations/README.md">Components</a> ·
  <a href="LICENSE">Apache 2.0</a> ·
  <a href="https://chomage.dev/">chomage.dev</a>
</p>

<h3 align="center">Your entire infrastructure in one private Git repository</h3>

Chomage is a GitOps tool that continuously reconciles your infrastructure with the state defined in your repository. The same declarative model governs machine enrollment, secure networking and the lifecycle of your applications.

## [Chomage components](docs/integrations/README.md)

<img align="right" width="32%" src="docs/images/diorama.webp" alt="A home network linked to rented servers in Paris and Berlin.">

- **[Talos Linux](docs/integrations/talos-linux.md)** as the Kubernetes OS.
- **[WireGuard](docs/integrations/wireguard.md)** to securely connect machines across sites.
- **[Chomage controllers](docs/applications/README.md)** to continuously reconcile Applications, Permissions and Networks.
- **[Chomage CLI](docs/cli/README.md)** to apply privileged changes on demand.
- **[Age encryption](docs/resources/core/key.md)** to protect credentials in Git.
- **[Flux](docs/integrations/flux.md)** to apply declarations from Git and manage releases with Helm.

## Chomage Features

- **[Agnostic Git support](docs/cli/init.md)** Declare your infrastructure with any Git hosting provider, from GitHub to any SSH system.
- **[Offline access recovery](docs/cli/recovery-check.md)** All the state needed to recover the infra is self-contained in the repository, optionally encrypted with a master password.
- **[Deploy your application](docs/resources/core/application.md)** Configure OCI registries and deploy any Helm application.
- **[Full-featured app integration](docs/resources/core/application.md#spec)** Dashboard integrations, managed application states, storage and metrics.
- **[Automatic updates](docs/resources/updater/update-policy.md)** Automatically update your infrastructure as soon as updates are available.
- **[Access control](docs/resources/core/kubernetes-access.md)** Grant Kubernetes permissions across the cluster or within specific namespaces.

## In other words, Chomage is…

- **Guided by the [GitOps](https://opengitops.dev/) philosophy**, with a declarative, versioned model that is automatically pulled and continuously reconciled.
- **Built by composing existing tools**, with the aim of letting new behavior emerge from their interactions.
- **Contributing a [unified declarative model](docs/resources/README.md)** for the components of your infrastructure.
