# Resources

For the user-facing API, see the [resource reference](../../docs/resources/README.md). For where each inventory lives, see [distributions](../../docs/distributions.md).

## Sharing an inventory

The [local server](server/reconciler.go) gives its child an authenticated Kubernetes API on loopback. Kine holds the inventory in memory. Ending the server discards the inventory. In a cluster, [InCluster](../incluster/incluster.go) supplies the Pod's API instead.

Pass one child to `server.WithChild`. Use [Compose](../compose/compose.go) to share that inventory among multiple children. Reuse the server across passes and call `Destroy` when done. Only supply its kubeconfig to trusted children. It grants full access to the local inventory.

## Reading resources

Use [ClientFromContext](context.go) for a dynamic client. [ReadSpec](spec.go) reads a cluster-scoped declaration and returns a revision to recheck before acting. The same kind and name can exist independently in two inventories.

## Maintaining definitions

Each package supplies its own Kubernetes v1 custom resource definitions to [Definitions](definitions.go) as a YAML filesystem. It checks them on every pass and leaves existing definitions in place when files disappear. A conflicting scope blocks the change. Conversion webhooks are unsupported.

See [Machine](../machine/machine.go) for a package that maintains only a definition and [Network](../network/reconcile.go) for a package that also uses its resources.
