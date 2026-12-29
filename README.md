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
  <a href="docs/resources/talos.chomage.dev/talos-enrollment.md">Installation guide</a> ·
  <a href="https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/docs/cli/README.md">CLI</a> ·
  <a href="docs/resources/README.md">YAML reference</a> ·
  <a href="docs/packages.md">Components</a> ·
  <a href="https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/LICENSE">Apache 2.0</a> ·
  <a href="https://chomage.dev/">chomage.dev</a>
</p>

<h3 align="center">Your entire infrastructure in one private Git repository</h3>

Chomage is a multi-agent system that continuously reconciles your infrastructure with the state defined in your repository. The same declarative model governs machine enrollment, secure networking and the lifecycle of your applications.

## [Chomage components](docs/packages.md)

<img align="right" width="32%" src="docs/images/diorama.webp" alt="A home network linked to rented servers in Paris and Berlin.">

- **[Talos Linux](docs/resources/talos.chomage.dev/talos-enrollment.md)** as the Kubernetes OS.
- **[WireGuard](docs/resources/networking.chomage.dev/network.md)** to securely connect machines across sites.
- **[Chomage controllers](https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/docs/applications/README.md)** to continuously reconcile Applications, Permissions and Networks.
- **[Chomage CLI](https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/docs/cli/README.md)** to apply privileged changes on demand.
- **[Age encryption](docs/resources/credentials.chomage.dev/credential.md)** to protect credentials in Git.
- **[Flux](docs/resources/operator.chomage.dev/operator.md#flux)** to apply declarations from Git and manage releases with Helm.

## Chomage Features

- **[Agnostic Git support](docs/distributions.md#from-your-computer)** Declare your infrastructure with any Git hosting provider, from GitHub to any SSH system.
- **[Offline access recovery](docs/resources/credentials.chomage.dev/identity.md)** All the state needed to recover the infra is self-contained in the repository, optionally encrypted with a master password.
- **[Deploy your application](https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/docs/resources/core/application.md)** Configure OCI registries and deploy any Helm application.
- **[Full-featured app integration](https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/docs/resources/core/application.md#spec)** Dashboard integrations, managed application states, storage and metrics.
- **[Automatic updates](https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/docs/resources/updater/update-policy.md)** Automatically update your infrastructure as soon as updates are available.
- **[Access control](https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/docs/resources/core/kubernetes-access.md)** Grant Kubernetes permissions across the cluster or within specific namespaces.

## In other words, Chomage is…

- **Guided by the [GitOps](https://opengitops.dev/) philosophy**, with a declarative, versioned model that is automatically pulled and continuously reconciled.
- **Built by composing existing tools**, with the aim of letting new behavior emerge from their interactions.
- **Contributing a [unified declarative model](docs/resources/README.md)** for the components of your infrastructure.
