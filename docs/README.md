# Chomage

You describe your infrastructure in a private Git repository. The same declarative model governs machine enrollment, networking and the lifecycle of your applications.

Flux keeps the resources in your cluster in sync with `main`. Controllers continuously reconcile your applications. Run `chomage` from your workstation to apply privileged changes, such as adding a WireGuard peer.

- [CLI](cli/README.md) — Set up and manage your infrastructure.
- [Resources](resources/README.md) — See what you can declare in YAML.
- [Components](components/README.md) — Learn what each component does.
