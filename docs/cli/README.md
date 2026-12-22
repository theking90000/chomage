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

On Linux or Apple silicon macOS, use Make and [Go](../../go.mod) to build the CLI from the root of the Chomage source repository.

```sh
make build
export PATH="$PWD/bin:$PATH"
```

This adds `chomage` to your current shell’s `PATH`. To cross-compile from Linux, run `make cross`. The macOS executable is `dist/bootstrap-darwin-arm64`.

### Temporary credentials on Linux and macOS

Run Chomage as your regular user. No mount, administrator access or SSH agent setup is required. Private keys and client profiles stay in memory. OpenSSH uses a short-lived signing socket for the selected Git role. Native clients receive their profile through a read-only pipe. During reconciliation, Git can reuse the reader’s SSH connection. Each revision check still queries the remote.

The CLI uses a private temporary directory for public SSH files and sockets. An abstract socket on Linux or an empty lock file on macOS prevents simultaneous use of a WireGuard recovery identity. The [external WireGuard watcher](watch.md#watch-an-external-linux-device) requires Linux.

### First checks

[Initialize a new instance](init.md) outside the source repository, or run these checks from the root of an existing instance.

```sh
chomage --validate
chomage recovery check
chomage --plan
```

The first two checks run offline. The plan compares your published declarations with your infrastructure.
