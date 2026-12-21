# Diagnose convergence

Work from the trusted **instance checkout**. Start offline. Check for local edits and verify that the checkout can recover its credentials.

```sh
git status --short --branch
git rev-parse HEAD
chomage --validate
chomage recovery check
```

With access to the remote and cluster authorized, compare HEAD with published `main`. Use the instance clients so the target comes from the checkout.

```sh
git ls-remote origin refs/heads/main
chomage --plan -v
chomage kubectl get nodes
```

Plan exits with `0` for convergence, `1` for local failure or invalid input, `2` for pending changes and `3` for a blocker. Use `-vv` for resource details and HTTP counts. Resolve identity, connectivity or trust failures before investigating delivery.

## Find the first stale layer

Run only the checks needed. Compare the desired revision and generation with observed status. An old Ready condition can outlive a spec change.

```sh
chomage kubectl -n chomage-sync get gitrepositories,ocirepositories,kustomizations
chomage kubectl -n chomage-apps get applications.chomage.dev,registries.chomage.dev,updatepolicies.chomage.dev,permissions.chomage.dev,networks.chomage.dev -o wide
chomage kubectl -n chomage-system get ocirepositories,helmreleases,deployments
chomage kubectl -n chomage-editor get ocirepositories,helmreleases,deployments
chomage kubectl -n chomage-updater get ocirepositories,helmreleases,deployments
```

1. **Sources.** Compare GitRepository `status.artifact.revision` with remote `main`. Compare the platform OCIRepository's `spec.ref.digest` and artifact revision with `Application/chomage.spec.digest`.
2. **Sync.** Check Kustomization `status.lastAppliedRevision`. `chomage-crds` and `chomage-platform` must match the same OCI revision. `chomage` must match Git. For `DependencyNotReady` on a Kustomization, check the schema sync first. A suspended or stalled Git sync requires inspection. A new revision still being applied can resolve automatically.
3. **Declarations.** Check `Ready`, `Reason` and the wide output's `Message`. For `RegistryUnapproved`, review the new source before running bootstrap. For `BootstrapRequired`, review the target namespace and installer in the CLI plan. `ReleasePlacementConflict` preserves an existing release at a different destination. Review [migration](../gitops.md#platform-updates) before making changes. For `Application/chomage`, `Progressing` identifies the pending Flux resource. A failed attempt can recover while bootstrap waits. Check `Stalled=True` against the current generation and attempted revision before intervening.
4. **Release and rollout.** Inspect the affected HelmRelease and workload separately. The platform exit code can be zero while an ordinary Application is failing.

```sh
# Set app to the ordinary Application name.
chomage kubectl -n chomage-apps get helmrelease "${app:?}" \
  -o jsonpath='{.metadata.generation}{" / "}{.status.observedGeneration}{"\n"}{range .status.conditions[*]}{.type}{" "}{.status}{" "}{.reason}{"\n"}{end}'
target=$(chomage kubectl -n chomage-apps get helmrelease "${app:?}" -o jsonpath='{.spec.targetNamespace}')
chomage kubectl -n "${target:?}" get deployments,statefulsets,daemonsets,pods
```

For pending grants, `chomage --plan` identifies the affected Permission or KubernetesAccess. For ClusterAccess, look for the affected control plane and API. Flux applying or removing a declaration cannot confirm the corresponding RBAC or firewall change.

Fix the [owning layer](../ownership.md). Allow in-flight work to finish. For authorized bootstrap changes, review the plan, run `chomage -v` and verify with a fresh plan. After a timeout, observe the target before retrying. Avoid patching managed children to make a symptom disappear.
