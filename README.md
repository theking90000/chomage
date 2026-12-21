# Chomage

Chomage manages a Talos and Kubernetes platform from a private Git instance. This repository contains the reusable product. Each installation has its own repository of YAML resources. The CLI and the in-cluster delivery layer consume the same branch.

```text
                     instance on main
                   /                  \
       bootstrap on demand         Flux continuously
       machines · trust · network  releases · services · dashboard
```

See the [ownership matrix](docs/ownership.md) for what needs a CLI run and what the cluster reconciles continuously. Start with the [resource reference](docs/resources/README.md) to see what each declaration controls and [how a change reaches a Pod](docs/gitops.md#ownership).

## Start

Build on Linux with Go 1.26.5 or later and Make. Put `bin/` on your PATH. Initialization and reconciliation use the built-in Talos and Kubernetes clients and embedded Flux manifests. Only the optional `chomage kubectl` and `chomage talosctl` commands require their respective executables. Start with an empty private Git remote. You can select a release before preparing a Debian 13 guest. [Installation prerequisites](infrastructure/bootstrap/installation/README.md) include the additional tools used for installation.

```sh
make build
export PATH="$PWD/bin:$PATH"
chomage init workshop
cd workshop
chomage create registry
chomage create machine
chomage create network
chomage create networkmember
chomage create clustermember
chomage --plan
chomage
```

For private packages, accept the selected Registry name (`chomage`) and enter a read-only pull credential. The CLI offers an optional [UpdatePolicy](docs/resources/update-policy.md) for the first Chomage release. Review the encrypted Key, [Application/chomage](docs/resources/application.md) and any policy together. The manifest digest pins the bundle containing the API definitions and the HelmReleases for the operator, [editor](applications/chomage/editor/) and [updater](applications/chomage/updater/). See [registry setup](docs/gitops.md#registry) for mirrors, public packages and deferred selection.

Use an empty private remote. During [init](infrastructure/bootstrap/scaffold/), register `git-reader` for reads and `git-bootstrap` for writes. Install the machine public key on Debian. Register `git-writer` separately when enabling cluster edits. Keep the master password. Each CLI editor shows one complete Git diff before committing and pushing to `main`.

A [Machine](docs/resources/machine.md) names a host. Set `spec.provisioning.address` for a fresh Debian installation. `chomage create network` sets `Cluster.spec.network` when it creates the first network. A [NetworkMember](docs/resources/network-member.md) declares a fixed private address and optional public WireGuard endpoint. Use a reachable IPv4 endpoint such as `192.0.2.10:51820` for the first control plane. A [ClusterMember](docs/resources/cluster-member.md) assigns its role. Edit ordinary YAML anywhere in the repository. You can group documents with `---` and commit and push them yourself. The network member editor generates its encrypted key in the same commit.

**Running `chomage` only reads Git.** It checks the clean checkout against remote `main`, observes the platform and reconciles it. The [installer](infrastructure/bootstrap/installation/README.md#adding-control-planes) starts with one control plane and can grow a running cluster to three using the same private management network. Give each control plane a WireGuard endpoint for recovery. **Approving disk erasure replaces Debian and can destroy the selected disk.** Flux applies Chomage resources directly. The [Application controller](applications/chomage/operator/) watches ordinary [Applications](docs/resources/application.md) and manages their HelmReleases. An optional [UpdatePolicy](docs/resources/update-policy.md) can report new releases or publish exact pins through the editor. Bootstrap establishes [workload namespaces](docs/resources/application.md#workload-identity). Ordinary Applications share a default namespace, so only deploy mutually trusted charts there. Choose a separate group with `spec.namespace` and run bootstrap once to establish it. See [GitOps setup](docs/gitops.md) for image publication and chart delivery.

On a new workstation, clone the private instance and run `chomage recovery check`. The [encrypted keys](docs/resources/key.md) and master password supply all bootstrap credentials. Set `CHOMAGE_PASSPHRASE` to skip interactive password input. See [recovery](docs/recovery.md) for native client commands.

For a short-lived client kubeconfig, use [KubernetesAccess](docs/resources/kubernetes-access.md). Manage private API connectivity separately with [ClusterAccess](docs/resources/cluster-access.md).

## Product map

| Area | Contents |
|---|---|
| [Applications](applications/) | [Chomage operator](applications/chomage/operator/), [CRDs](applications/chomage/crds/), [release bundle](applications/chomage/release/), [optional dashboard](applications/chomage/dashboard/) and [HTTP catalog example](applications/catalog/http/) |
| [Infrastructure](infrastructure/) | [Bootstrap](infrastructure/bootstrap/), [machine discovery](infrastructure/machines/) and [pre-cluster networking](infrastructure/networking/) |
| [Integrations](integrations/) | Git, Kubernetes, [Flux resources](integrations/flux/resources/), [delivery](integrations/flux/delivery/) and encrypted recovery |
| [Configuration](configuration/intent/) | Shared, strict parser for instance documents |

## Develop offline

```sh
bin/bootstrap --config tests/fixtures/offline/chomage.yaml --offline tests/fixtures/offline/observed.json
make check
python3 tests/init_recovery.py
python3 applications/chomage/dashboard/chart-tests/check.py
python3 applications/catalog/http/chart-tests/check.py
make cross
make arm-test
```

The [offline fixture](tests/fixtures/offline/) uses historical YAML and synthetic observations. For a new instance, use the [current resource examples](docs/resources/README.md). The CLI reports exit code 0 for successful validation or convergence, 1 for invalid input or a local failure, 2 for pending changes and 3 for a blocked plan. `--json` excludes machine addresses, MACs, UUIDs and keys. The arm64 tests use user-mode QEMU. The [frontend](applications/chomage/dashboard/frontend/) has its own Node build and tests.

[Architecture and ownership](docs/architecture.md) · [Coverage of the reference infrastructure](docs/coverage.md) · [Recovery](docs/recovery.md)
