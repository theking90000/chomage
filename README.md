<h1 align="center">
  <a href="https://chomage.dev/">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="website/public/images/social/chomage-dark.png">
      <img src="website/public/images/social/chomage.png" width="100%" alt="Chomage · Your stack, in sync.">
    </picture>
  </a>
</h1>

Chomage provides declarative infrastructure management with Kubernetes. A private Git repository describes machines, WireGuard networks, cluster settings and applications. Chomage reconciles that configuration from your workstation and can continue applying changes inside the cluster.

## Your stack, in sync

[Getting started](docs/setup.md) introduces the two workstation commands. `chomage` prepares and commits configuration. `chomage-k8s` applies a selected commit, including Talos Linux installation on [supported machines](docs/machines.md).

- [How it works](docs/packages.md) explains how declarations fit together.
- [Infrastructure](docs/README.md) covers machines, networking and administrative access.
- [Applications](docs/applications/README.md) extend the cluster with routing, DNS, storage, backup and automation.
- [Resource API](docs/resources/README.md) and [CLI reference](docs/commands.md) document the available configuration and commands.

[Documentation](https://chomage.dev/docs) · [Contributing](.github/engineering-workflow.md) · [Apache 2.0](LICENSE)
