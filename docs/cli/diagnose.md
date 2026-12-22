# Find out why a change hasn’t taken effect

Start in your private checkout. Check which revision you published and whether the CLI can read your declarations and credentials.

```sh
git status --short --branch
git rev-parse HEAD
chomage --validate
chomage recovery check
git ls-remote origin refs/heads/main
```

If your checkout matches the published `main` branch, run [`chomage --plan -v`](plan.md#read-the-report). Resolve any identity or connectivity problem before trying to apply changes.

## The cluster still has the old declaration

```sh
chomage kubectl -n chomage-sync get gitrepositories,ocirepositories,kustomizations -o yaml
```

Compare the GitRepository’s `status.artifact.revision` with the commit on `main`. Then check `status.lastAppliedRevision` on each Kustomization. Flux can fetch a revision before Kubernetes has accepted its resources.

| Kustomization | Expected revision |
| --- | --- |
| `chomage` | The Git commit with your declarations |
| `chomage-extensions` | The same commit, for resources supplied by Applications |
| `chomage-crds` | The selected Chomage bundle |
| `chomage-platform` | The same bundle as `chomage-crds` |

If `chomage` or `chomage-platform` reports `DependencyNotReady`, check `chomage-crds` first. For `chomage-extensions`, check `chomage` first.

If Kubernetes still doesn’t recognize a resource supplied by an Application, check its [definition source and sync](../applications/core.md#resource-definitions). For the [HTTPMessage provider](../../applications/http/#serving-httpmessages), run the following command.

```sh
chomage kubectl -n chomage-apps get ocirepository/chomage-def-greetings kustomization/chomage-def-greetings -o yaml
```

Compare the digest with the Application’s pin or the HelmRelease’s `status.lastAttemptedRevisionDigest`. If Flux applied the definition but cannot sync the declarations, check the `chomage-extension-sync` Role and RoleBinding in `chomage-apps`.

## An application still serves the old release

For [`welcome`](../resources/core/application.md#example), check the Application and the release the operator manages.

```sh
chomage kubectl -n chomage-apps get applications.chomage.dev welcome -o yaml
chomage kubectl -n chomage-apps get helmrelease welcome -o yaml
chomage kubectl -n chomage-work-default get deployments,statefulsets,daemonsets,pods
```

For another application, use the HelmRelease’s `spec.targetNamespace` in the last command. On the HelmRelease, compare `status.observedGeneration` with `metadata.generation` before relying on a condition. A running Pod can belong to the previous release or have started after Helm timed out.

| Reason | Next check |
| --- | --- |
| `RegistryUnapproved` | Review the [Registry](../resources/core/registry.md) and its credentials before approving it with the CLI. |
| `WaitingForInstaller` | Check the [access controller](../applications/core.md#workload-access) and the installer ServiceAccount in `chomage-apps`. |
| `WaitingForDefinitions` or `DefinitionsFailed` | Check the Application’s OCIRepository and Kustomization in `chomage-apps`. |
| `ReleasePlacementConflict` | Check whether [`spec.namespace`](../resources/core/application.md#application-isolation) changed after installation. Moving a release requires a separate installation and data migration. |

## Chomage is still updating

Run `chomage -v` to follow each component as it rolls out. For a read-only check, use `chomage --plan -v`.

If the CLI reports that the bundle doesn’t provide a required HelmRelease, [select a compatible release](update-chomage.md#select-a-release). Two builds of the same version can contain different components. The digest identifies the build.

If the bundle includes the HelmRelease but it’s missing from the cluster, Flux can restore it. Check the inventory of `chomage-platform` to see which releases Flux applied.

Compare the digest in [Application/chomage](../resources/core/application.md#the-chomage-platform) with the platform OCIRepository’s `spec.ref.digest` and fetched artifact. Check that both bundle Kustomizations applied that revision.

```sh
chomage kubectl -n chomage-apps get applications.chomage.dev chomage -o yaml
chomage kubectl -n chomage-sync get ocirepository chomage-platform -o yaml
chomage kubectl -n chomage-sync get kustomization chomage-platform -o yaml
chomage kubectl -n chomage-system get ocirepositories,helmreleases,deployments
chomage kubectl -n chomage-editor get ocirepositories,helmreleases,deployments
chomage kubectl -n chomage-updater get ocirepositories,helmreleases,deployments
```

Check the attempted revision and generation if Flux reports `Stalled=True`. A failed attempt can recover on retry. For each Deployment, check that the current generation has rolled out and all desired replicas are updated, ready and available. An old Pod can still serve traffic during a failed rollout.

If the operator cannot select a repair release, [recover the update from your workstation](update-chomage.md#if-an-update-stalls).

## Access hasn’t changed

A grant can still be active after Flux removes the declaration. Check `chomage --plan` for the affected Permission or KubernetesAccess. For ClusterAccess, look for the control plane and API. [Apply the change](reconcile.md) from your workstation and run the plan again.
