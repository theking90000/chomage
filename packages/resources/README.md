# Resources

Independent reconcilers share declarations and observations through a local
Kubernetes API. Each module publishes its own CRDs. Clients use `client-go`
to access the inventory. Conversion webhooks are unsupported.

The upstream Kubernetes API extensions server runs locally with Kine
providing in-memory storage. It requires no cluster or external etcd.

## Resource identity

A Chomage resource is identified by its kind and name in the supplied
inventory. For example, `Machine/beacon` and `NetworkMember/beacon` can
coexist. Two independent inventories can each contain `Machine/beacon`.

Chomage CRDs use `scope: Cluster`, the Kubernetes term for an API-wide
resource. A declaration needs only `metadata.name` for identification.
Native Kubernetes resources keep their own scoping rules.

Kubernetes fixes a CRD's scope at creation. Resources reports `Blocked`
when an older definition has a different scope and leaves its data intact.
Before importing into a fresh inventory, resolve duplicate names within
each kind and reseal any credentials bound to the old namespace.

## Build

From the repository root with Go 1.26.5 or later, run

```sh
go build -o resources ./packages/resources/cmd/resources
```

## Run with the native host

Resources waits for reconciliation requests on standard input. Each request
supplies one trusted native child command. Keep the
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

Resources keeps the kubeconfig in memory and adds it to the child's context
with `resources.WithKubeconfig`. Use `resources.ClientFromContext(ctx)`
for a dynamic client or `resources.KubeconfigFromContext(ctx)` for a copy
of the kubeconfig. The native executable sends only the kubeconfig to the
child, encoded as base64 in the JSON field `kubeconfig`.

When embedding Resources in Go, import
`github.com/theking90000/chomage/packages/resources/server`, pass one child
to `server.Reconciler` through `server.WithChild(ctx, child)` and call its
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
