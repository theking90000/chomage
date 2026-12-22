# Reset a dedicated lab platform

**Destructive.** Use only for an explicitly authorized clean reinstall of Chomage and its dedicated Flux installation. Preserve Git, credentials in the checkout, Talos, disks, etcd, nodes, Kubernetes system namespaces and persistent data. For ordinary drift, [diagnose convergence](../docs/cli/diagnose.md) first.

## 1. Verify recovery and target

[Build the CLI](../docs/cli/README.md#getting-started) and run it from the trusted instance checkout. Pause concurrent edits and bootstrap runs.

```sh
command -v chomage
git status --short --branch
git rev-parse HEAD
git ls-remote origin refs/heads/main
chomage --validate
chomage recovery check
chomage kubectl get namespace kube-system -o jsonpath='{.metadata.uid}{"\n"}'
chomage kubectl get nodes
```

Require clean, published `main`, a retrievable platform pin and working recovery credentials. Match the cluster UID and nodes against an independent trusted record. Stop on any mismatch.

## 2. Review the removal list

```sh
chomage kubectl get namespaces,crds,clusterroles,clusterrolebindings,validatingadmissionpolicies,validatingadmissionpolicybindings -L chomage.dev/owner,chomage.dev/instance
chomage kubectl get kustomizations,helmreleases,gitrepositories,ocirepositories,helmrepositories -A
chomage kubectl get rolebindings,pvc -A
chomage kubectl get pv
chomage kubectl api-resources --verbs=list --namespaced -o name
```

- List every discovered namespaced type in the target namespaces with `chomage kubectl -n "$ns" get "$type" -o name`. Check each affected CRD's instances across **all** namespaces. Inspect finalizers, Helm hooks, storage, retained application namespaces and grants elsewhere.
- Match bootstrap ownership (`chomage.dev/owner=bootstrap` and `chomage.dev/instance=<cluster UID>`) with the [inventory](../integrations/flux/resources/). Verify Flux Kustomization, Helm and any legacy provisioner ownership separately. A name prefix alone proves nothing.
- Record exact resource paths and UIDs. Stop for shared Flux, foreign objects, persistent data at risk, uncertain ownership, missing observations or dependencies outside the approved scope.

## 3. Remove in dependency order

For each reviewed object, set `path` to its exact Kubernetes API path and `uid` to its reviewed UID. For example, the schema sync path is `/apis/kustomize.toolkit.fluxcd.io/v1/namespaces/chomage-sync/kustomizations/chomage-crds`. Recheck identity before deletion.

```sh
printf '{"apiVersion":"v1","kind":"DeleteOptions","preconditions":{"uid":"%s"}}' "${uid:?}" |
  chomage kubectl delete --raw "${path:?}" -f - >/dev/null
```

Check the exit status and verify absence after each step. On a conflict, timeout or stuck finalizer, inspect the object and its controller. Never force deletion or strip finalizers.

1. Check `spec.deletionPolicy=Orphan` on each sync and `prune=false` on the schema sync. Remove the `chomage-extensions`, `chomage` and `chomage-platform` Kustomizations, then the schema Kustomization. Confirm reconciliation has stopped.
2. Verify backups and each chart’s data retention policy. Remove ordinary Application declarations and wait for the owned HelmReleases to uninstall and their definition syncs to stop. Preserve shared workload namespaces and retained data. Resolve any remaining controller finalizers before stopping their controllers.
3. Remove the updater, editor, Permission, Network and access controller HelmReleases, then the operator HelmRelease. Keep Flux, installer permissions, accounts and sources available until Helm finishes.
4. Remove reviewed remaining declarations, sources and dedicated Chomage namespaces. Verify each Chomage and Flux API has zero instances cluster-wide before removing its CRD. Retire `flux-system` only after Flux has finalized all its objects.
5. Remove the reviewed cluster bindings before their roles and admission bindings before their policies. Remove only the verified empty, dedicated CRDs.

## 4. Rebuild and verify

Repeat the inventory. Confirm the original cluster UID, nodes and system namespaces remain and the reviewed installation is gone. Stop if the plan proposes any machine operation outside scope.

```sh
chomage --plan -v
```

After reviewing the plan, run `chomage -v`. If the schema sync is still starting, wait for it before reassessing.

```sh
chomage kubectl -n chomage-sync wait --for=condition=Ready kustomization/chomage-crds --timeout=5m
chomage kubectl -n chomage-sync wait --for=condition=Ready kustomization/chomage-platform kustomization/chomage kustomization/chomage-extensions --timeout=5m
chomage --plan -v
```

[Verify revisions and rollouts](../docs/cli/diagnose.md). Reapply only when fresh observations show authorized work remaining. Finish with a clean plan and report workload health separately.
