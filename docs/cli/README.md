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

### Temporary credentials on macOS

Offline validation and recovery checks need no mount. Before opening the management tunnel or projecting credentials for external tools, prepare a private [tmpfs](https://keith.github.io/xcode-man-pages/mount_tmpfs.8.html) once per boot. Start with an unused mount point and run Chomage as your regular user.

```sh
sudo mkdir /Volumes/Chomage &&
  sudo mount_tmpfs -e -s 64m /Volumes/Chomage &&
  sudo chmod 700 /Volumes/Chomage &&
  sudo chown "$(id -u)" /Volumes/Chomage
```

The CLI checks the filesystem, owner and permissions before use. After all sessions exit, you can run `sudo umount /Volumes/Chomage && sudo rmdir /Volumes/Chomage`. The [external WireGuard watcher](watch.md#watch-an-external-linux-device) requires Linux.

### First checks

[Initialize a new instance](init.md) outside the source repository, or run these checks from the root of an existing instance.

```sh
chomage --validate
chomage recovery check
chomage --plan
```

The first two checks run offline. The plan compares your published declarations with your infrastructure.
