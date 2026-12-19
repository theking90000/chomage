# Chomage

Chomage manages a Talos and Kubernetes platform from a private Git instance. This repository contains the reusable product. Each installation has its own repository of YAML resources. The CLI and the in-cluster delivery layer consume the same branch.

```text
                     instance on main
                   /                  \
       bootstrap on demand         Flux continuously
       machines · trust · network  releases · services · dashboard
```

## Start

Build on Linux with Go 1.26 and Make. Put `bin/` on your PATH. For protected initialization install `talosctl` v1.14.8 first. Use an existing empty private Git remote and a fresh Debian 13 guest. [Installation prerequisites](infrastructure/bootstrap/installation/README.md) include the additional tools used for installation.

```sh
make build
export PATH="$PWD/bin:$PATH"
chomage init workshop
cd workshop
chomage create machine
chomage
```

The [initializer](infrastructure/bootstrap/scaffold/) asks for the URL of an existing empty private repository and defaults to password protection. Install the displayed public keys with their indicated permissions. It can publish the first commit with a dedicated SSH writer. Each new instance begins as a draft.

The [resource reference](docs/resources/) describes all supported kinds and their fields. A protected instance starts with a `Cluster` and [one encrypted Key per identity](docs/resources/key.md). Rename, regroup or move them freely. Commit ordinary `*.yaml` files anywhere in the repository. You can group several resources in a file with `---` and include an optional root README. The resource kind and name define its identity. See the [combined example](examples/chomage.yaml).

**Running `chomage` only reads Git.** It checks that the checkout is clean and matches remote `main`, then reconciles the infrastructure. Use `chomage create machine` for guided authoring. For handwritten YAML, commit and push directly or run `chomage publish` to review the diff and publish related keys together. Only the explicit authoring commands use the publisher. Set `CHOMAGE_PASSPHRASE` to supply the master passphrase for the session.

**Adding a machine?** See the [Machine example and field reference](docs/resources/machine.md#new-machine). For a new control plane, declare the name, role and address. Chomage discovers hardware on each run. For a private cluster network, declare one [Tunnel](docs/resources/tunnel.md) before enrollment. To add a [worker](docs/resources/machine.md#new-worker), declare another Machine.

Run `bootstrap` from the instance for platform reconciliation. Use `bootstrap --plan` for a read-only comparison. [Changes to applications](docs/gitops.md) go directly to `main`. Flux translates the resources in the cluster. The product owns all deployment instructions, controller configuration and Helm charts.

For a new workstation, clone the private instance and run `chomage` with the master password. [Recovery](docs/recovery.md) explains what Git protects and what remains external. To use the clients directly, run `chomage kubectl get nodes` or `chomage talosctl --nodes <hub-ip> version`.

**Current scope.** The [first installation](infrastructure/bootstrap/installation/README.md) supports a single control plane and sequential worker enrollment with a Tunnel. Debian receives a verified boot image and private machine configuration over SSH. **Approving disk erasure replaces Debian and can destroy the selected disk.** The [verification record](docs/progress.md) distinguishes offline checks from outstanding lab trials.

## Product map

| Area | Contents |
|---|---|
| [Applications](applications/) | [Dashboard](applications/dashboard/), [Flux binding](applications/flux/), [HTTP test](applications/http/) and their deployment definitions |
| [Infrastructure](infrastructure/) | [Bootstrap](infrastructure/bootstrap/), [machine discovery](infrastructure/machines/) and [pre-cluster networking](infrastructure/networking/) |
| [Integrations](integrations/) | Git, Kubernetes, Flux reconciliation and encrypted recovery |
| [Configuration](configuration/intent/) | Shared, strict parser for instance documents |

## Develop offline

```sh
bin/bootstrap --config examples/chomage.yaml --offline examples/observed.json
make check
python3 tests/init_recovery.py
python3 applications/dashboard/chart-tests/check.py
python3 applications/http/chart-tests/check.py
make cross
make arm-test
```

The example is synthetic. The CLI reports exit code 0 for successful validation or convergence, 1 for invalid input or a local failure, 2 for pending changes and 3 for a blocked plan. `--json` excludes machine addresses, MACs, UUIDs and keys. The arm64 tests use user-mode QEMU. The [frontend](applications/dashboard/frontend/) has its own Node build and tests.

[Architecture and ownership](docs/architecture.md) · [Coverage of the reference infrastructure](docs/coverage.md) · [Recovery](docs/recovery.md)
