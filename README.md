# Chomage

Describe a Talos, Kubernetes and Flux deployment in Git. From the instance checkout, run `bootstrap`. The reusable product and the private instance have separate repositories.

Bootstrap observes existing clusters without changing Talos or etcd. With [explicit GitOps configuration and a scoped local grant](docs/gitops.md), it publishes the generated branch, connects Flux, verifies application responses and supports controlled retirement.

## Try it offline

Use Linux with Go 1.26 and Make. The first build downloads the dependencies pinned in `go.sum`.

```sh
make build
bin/bootstrap --config examples/chomage.yaml --validate
bin/bootstrap --config examples/chomage.yaml --offline examples/observed.json
```

The example uses synthetic data and should return an empty plan. An offline observation can never authorize a change.

## Adopt a cluster

1. Start a private instance from [the example](examples/chomage.yaml). Replace all identifiers and versions. Each CA fingerprint covers the DER-encoded X.509 certificate with SHA-256. The system UID identifies the `kube-system` namespace. Independently confirm the hardware UUID, active MAC, boot mode and exact system disk size.
2. Install the binary on your PATH together with the matching `talosctl` and `kubectl-1.37` clients. Keep the two single-cluster profiles with embedded certificates outside Git, owned by your account and readable only by you. The Talos context and Kubernetes cluster name must match `cluster.name`. Both profiles must point to declared control planes.
3. Commit your changes in the instance checkout. Select the dedicated profiles for the session.

```sh
export TALOSCONFIG="$HOME/.config/chomage/workshop/talosconfig"
export KUBECONFIG="$HOME/.config/chomage/workshop/kubeconfig"
bootstrap
```

Use `--json` for a report that excludes addresses, MACs, UUIDs and keys. Exit codes are 0 for successful validation or convergence, 1 for invalid input or local access failure, 2 for pending changes and 3 for a blocked plan. Resolve the cause and run the same command. Loss of connectivity never means a node should be removed.

## Development

```sh
make check
go test -race -cover ./...
make cross
make arm-test
```

`make cross` writes static Linux binaries and checksums to `dist/`. `make arm-test` runs the arm64 test suite under user-mode QEMU using `qemu-aarch64-static`.

- [Private GitOps delivery](docs/gitops.md)
- [Architecture and ownership](docs/architecture.md)
- [Coverage of the reference infrastructure](docs/coverage.md)
- [Verification status and limitations](docs/progress.md)
