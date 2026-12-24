# Resources

Independent reconcilers share declarations and observations through a local
Kubernetes API. Each module publishes its own CRDs. Clients use `client-go`
to access the inventory. Conversion webhooks are unsupported.

The upstream Kubernetes API extensions server runs locally with Kine
providing in-memory storage. It requires no cluster or external etcd.

## Build

From the repository root with Go 1.26.5 or later, run

```sh
go build -o resources ./packages/resources/cmd/resources
```

## Run with the native host

Resources waits for reconciliation requests on standard input. Each request
supplies one trusted native child command as the environment. Keep the
command fixed across passes. Resources reuses the same child. Use Compose
to share access among several reconcilers.

Try two passes with an empty Compose instance.

```sh
go build -o compose ./packages/compose/cmd/compose
printf '%s\n' '{"path":"./compose"}' '{"path":"./compose"}' | ./resources
```

The first pass starts the authenticated HTTPS API on loopback, checks
readiness, invokes the child and returns `Pending`. Later passes report the
child’s result. Empty Compose returns `Converged` on the second pass.

## Use the inventory

Resources keeps the kubeconfig in memory and passes it to the child in
`resources.Environment`. The `Kubeconfig []byte` field is encoded as base64
in the JSON field `kubeconfig`. Pass the bytes to
`clientcmd.RESTConfigFromKubeConfig` to configure `client-go`.

When embedding Resources in Go, import
`github.com/theking90000/chomage/packages/resources/server`, pass one child
to `server.Reconciler` through `base.WithEnvironment` and call its
`Destroy()` method when finished.

**Anyone with the kubeconfig has full access to the local inventory.**
Accept only trusted child commands. The inventory disappears when Resources
exits.

## Register package CRDs

Keep your package’s `apiextensions.k8s.io/v1` YAML definitions in `crds/`.
`resources.Definitions` accepts an `fs.FS`.

```go
//go:embed crds/*.yaml
var definitions embed.FS
```

Place the definitions before the child that needs them.

```go
compose.Sequential{resources.Definitions(definitions), child}
```

Resources checks the definitions on every pass and returns `Pending` after
changes. Compose runs the child once the definitions converge. Removing a
file leaves the CRD in the inventory.
