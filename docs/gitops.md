# Flux on one branch

The instance owns `main`. Flux reads a sparse checkout of `deploy/` and `resources/services/`. Its [GitRepository](https://fluxcd.io/flux/components/source/gitrepositories/#sparse-checkout) also filters the artifact to those directories. This limits the published artifact. The read-only Git deploy key is still repository-wide. Encryption of all private material remains essential.

```text
Git main ──→ GitRepository ──→ Kustomization (./deploy)
                                     │
                  ┌──────────────────┴────────────────────┐
            Kubernetes objects                      HelmRelease
                  │                                       │
             controllers                      OCI chart + valuesFrom
```

[Bootstrap](../applications/flux/binding.go) connects the cluster, owns the restricted namespaces, service account, Role, RoleBinding, immutable Git Secret and two named Flux objects. It refuses to adopt foreign resources or redirect credentials. A short-lived local grant is optional. On a recovered workstation, a needed change is displayed for one-run approval. A clean deployment needs no grant.

The initial binding can reconcile ConfigMaps, Deployments and Services in its target namespace. A Helm workload needs a Helm controller, explicit permissions on the appropriate Flux objects and a release-scoped installer. Avoid giving an application controller credentials for the Talos or Kubernetes CAs.

## Edit an application

1. Edit a native input file in the instance. For a Helm release, the [dashboard example](../applications/dashboard/examples/) turns `values.yaml` into a ConfigMap through Kustomize. Its name is referenced by [HelmRelease valuesFrom](https://fluxcd.io/flux/components/helm/helmreleases/#values-references). The chart stays in the product and is distributed by immutable OCI reference.
2. Review the rendered resources with `kubectl kustomize deploy`. The [HTTP example](../applications/http/) uses a local Kustomize replacement to serve one line of public text without an extra controller.
3. Commit and push to main. The cluster reconciles without an operator laptop, a dashboard, a code generator or a CI job. A change to a machine still requires bootstrap.
4. Check the actual revision, the reconciler conditions and individual workloads separately. A reconciled commit does not establish application readiness or data integrity.

## Operate the binding

From a clean checkout run `bootstrap --plan`. Bootstrap compares the local and remote commits using the recovered read key. It checks the current observed generations of both Flux resources and their exact Git revisions. The normal command can push committed, fast-forward changes with the dedicated publisher after confirmation. A newer remote main, detached checkout, untracked deployment edits or a conflicting Git origin stop the operation. The command never merges Git history.

Flux prunes removed declarations. For stateful workloads separate durable storage from the workload lifecycle and explicitly review retention and restore requirements before removing anything. The HTTP example is disposable. Removing its Kustomize entry and files returns the test namespace to the initial inventory. The root Kustomization uses the Orphan deletion policy, so deleting the binding itself cannot serve as an application uninstall command.

Legacy snapshots that mention a generated branch are historical evidence. For an existing destination, suspend the scoped Kustomization, verify its current inventory, prepare the equivalent `deploy/` tree on main and confirm the new source revision before resuming. Verify both inventories before allowing further changes. The reconciler deliberately refuses silent rewrites of existing source references.
