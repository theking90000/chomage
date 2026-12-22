# Chomage CLI

| Task | Command |
| --- | --- |
| [Start a new instance](init.md) | `chomage init` |
| [Declare a resource](create.md) | `chomage create` |
| [Check your YAML before committing](validate.md) | `chomage --validate` |
| [See what needs to change](plan.md) | `chomage --plan` |
| [Install your first control plane](install.md) | `chomage` |
| [Apply privileged changes](reconcile.md) | `chomage` |
| [Recover access on a new workstation](recovery-check.md) | `chomage recovery check` |
| [Inspect the cluster](kubectl.md) | `chomage kubectl` |
| [Inspect a machine](talosctl.md) | `chomage talosctl` |
| [Export a WireGuard configuration or kubeconfig](export.md) | `chomage export` |
| [Switch WireGuard relays automatically](watch.md) | `chomage watch` |

## Common tasks

- [Add a worker](install.md#add-a-worker) or [add control planes](install.md#add-control-planes)
- [Find out why a change hasn’t taken effect](diagnose.md)
- [Update Chomage](update-chomage.md)
- [Resume an interrupted installation](install.md#if-installation-stops)
- [Replace a failed control plane](replace-control-plane.md)

## Getting started

On Linux, use Make and [Go](../../go.mod) to build the CLI from the root of the Chomage source repository.

```sh
make build
export PATH="$PWD/bin:$PATH"
```

This adds `chomage` to your current shell’s `PATH`. [Initialize a new instance](init.md) outside the source repository, or run these checks from the root of an existing instance.

```sh
chomage --validate
chomage recovery check
chomage --plan
```

The first two checks run offline. The plan compares your published declarations with your infrastructure.
