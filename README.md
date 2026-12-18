# Chomage

Chomage manages a Talos and Kubernetes platform from a private Git instance. This repository contains the reusable product. Each installation has its own repository with machine files, public configuration, native Flux inputs and encrypted recovery material.

```text
                     instance on main
                   /                  \
       bootstrap on demand         Flux continuously
       machines · trust · network  releases · services · dashboard
```

## Start

Build on Linux with Go 1.26 and Make. Put `bin/` on your PATH. Git needs an author identity.

```sh
make build
export PATH="$PWD/bin:$PATH"
chomage init workshop
cd workshop
bootstrap --validate
```

The [initializer](infrastructure/bootstrap/scaffold/) asks for the URL of an existing empty private repository and defaults to password protection. Install the displayed public keys with their indicated permissions. It can publish the first commit with a dedicated SSH writer. Each new instance begins as a draft.

Configure each machine under `resources/machines/` and commit the files. Run `bootstrap` from the instance for platform reconciliation. Use `bootstrap --plan` for read-only inspection after access has been established. [Changes to applications](docs/gitops.md) go directly to main. Flux consumes `deploy/` without a generated branch.

For a new workstation, start from a trusted clone and run `bootstrap` with the master password. [Recovery](docs/recovery.md) explains the role keys and the limits of an encrypted snapshot. Git, network reachability, external storage and provider console access are independent prerequisites.

**Current scope.** Existing-cluster adoption, private Flux delivery and password recovery are implemented. The fresh Debian installation path is under development. Do not rely on an unverified path for destructive changes. Check the [verification record](docs/progress.md) before operating a cluster.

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
make cross
make arm-test
```

The example is synthetic. The CLI reports exit code 0 for successful validation or convergence, 1 for invalid input or a local failure, 2 for pending changes and 3 for a blocked plan. `--json` excludes machine addresses, MACs, UUIDs and keys. The arm64 tests use user-mode QEMU. The [frontend](applications/dashboard/frontend/) has its own Node build and tests.

[Architecture and ownership](docs/architecture.md) · [Coverage of the reference infrastructure](docs/coverage.md) · [Recovery](docs/recovery.md)
