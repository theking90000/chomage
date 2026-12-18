# Chomage

Chomage manages a Talos and Kubernetes platform from a private Git instance. This repository contains the reusable product. Each installation has its own repository of YAML resources. The CLI and the in-cluster delivery layer consume the same branch.

```text
                     instance on main
                   /                  \
       bootstrap on demand         Flux continuously
       machines · trust · network  releases · services · dashboard
```

## Start

Build on Linux with Go 1.26 and Make. Put `bin/` on your PATH. `bootstrap init` uses your configured Git identity when available. On a fresh workstation it can create the first commit with a temporary bootstrap identity without changing your Git configuration.

```sh
make build
export PATH="$PWD/bin:$PATH"
bootstrap init workshop
cd workshop
bootstrap create machine
bootstrap create tunnel
bootstrap --validate
bootstrap recovery check
bootstrap --plan
```

The [initializer](infrastructure/bootstrap/scaffold/) asks for the URL of an existing empty private repository and defaults to password protection. Install the displayed public keys with their indicated permissions. It can publish the first commit with a dedicated SSH writer. Each new instance begins as a draft.

The [resource reference](docs/resources/) describes all supported kinds and their fields. A protected instance starts with a `Cluster` and an encrypted `Keyring`. Rename, regroup or move them freely. Commit ordinary `*.yaml` files anywhere in the repository. You can group several resources in a file with `---` and include an optional root README. The resource kind and name define its identity. See the [combined example](examples/chomage.yaml).

Use `chomage` or `bootstrap` for the same CLI. The interactive `create` command saves each declaration in a local commit, without unlocking the Keyring or contacting the network. A Tunnel is optional for standalone hosts. Run the normal command to review publication and enrollment.

**Adding a machine?** See the [Machine example and field reference](docs/resources/machine.md#new-machine). For a new control plane, declare the name, role and address. Bootstrap discovers and records the hardware after you verify the guest's identity. For a private cluster network, declare one [Tunnel](docs/resources/tunnel.md) before enrollment. To add a [worker](docs/resources/machine.md#new-worker), declare another Machine.

Run `bootstrap` from the instance for platform reconciliation. Use `bootstrap --plan` for a read-only comparison. [Changes to applications](docs/gitops.md) go directly to `main`. Flux translates the resources in the cluster. The product owns all deployment instructions, controller configuration and Helm charts.

For a new workstation, start from a trusted clone and run `bootstrap` with the master password. [Recovery](docs/recovery.md) explains the role keys and the limits of an encrypted snapshot. Git, network reachability, external storage and provider console access are independent prerequisites.

**Current scope.** Initialization, offline recovery, observation, chart rendering and Git delivery have separate [verification records](docs/progress.md). The [first-installation flow](infrastructure/bootstrap/installation/README.md) supports one control plane and, with a Tunnel, sequential worker enrollment on disposable Debian 13 KVM guests. Each installation requires console checks and explicit destructive approvals. End-to-end hardware trials are pending.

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
