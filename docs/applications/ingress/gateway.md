# Gateway CRD migration

Chomage Ingress now attaches routes directly to a cluster-scoped
[Edge](../edge/edge.md). It no longer creates a Gateway for each Edge.
Older manifests that specify only a parent name and namespace still
select a Gateway by default.

Before upgrading, find the Edge with `kubectl get edges.edge.chomage.dev`.
For a route that used Gateway `chomage-ingress/internet`, replace the
entire parent list under `spec` with the following fields.

```yaml
parentRefs:
  - group: edge.chomage.dev
    kind: Edge
    name: internet
```

Keep `metadata.namespace` on the route. Remove the namespace from the
parent. For shared TLS Secrets, update the [ReferenceGrant](reference-grant.md)
to allow ServiceAccounts in the Ingress namespace.

After upgrading, verify the [HTTPRoute conditions](http-route.md#check-the-route).
Routes managed by other Gateway controllers can keep their Gateway parents.
