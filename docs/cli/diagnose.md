# Find out why a change hasn’t taken effect

Start in your private checkout. Check which revision you published and whether the CLI can read your declarations and credentials.

```sh
git status --short --branch
git rev-parse HEAD
chomage --validate
chomage recovery check
git ls-remote origin refs/heads/main
```

Compare the commit from `git rev-parse HEAD` with the one from `git ls-remote`. If they match and your checkout is clean, run [`chomage --plan -v`](plan.md#read-the-report). Before applying changes, make sure you can reach the intended machines and verify their identities.

## An application still serves the old release

If you changed the message served by [`welcome`](../resources/core/application.md#example), check which message the cluster has received.

```sh
chomage kubectl -n chomage-apps get applications.chomage.dev welcome -o yaml
```

If `spec.values.message` still contains the old text, [check which commit reached the cluster](#the-cluster-still-has-the-old-declaration).

If the new text is there, check the `Ready` condition. When an update is blocked, the previous release can keep serving requests.

| Reason | Next check |
| --- | --- |
| `RegistryUnapproved` | Review the [Registry](../resources/core/registry.md) and its credentials before approving it with the CLI. |
| `WaitingForInstaller` | Check whether the installer ServiceAccount exists in `chomage-apps`. |
| `WaitingForDefinitions` or `DefinitionsFailed` | [Check the resource definitions](#unrecognized-resource-types). |
| `ReleasePlacementConflict` | Check whether [`spec.namespace`](../resources/core/application.md#application-isolation) changed after installation. Moving a release requires a separate installation and data migration. |

If the release is ready, check `/message.txt` again. It can take a moment for the new text to appear.

### Check the release and its Pods

```sh
chomage kubectl -n chomage-apps get helmrelease welcome -o yaml
chomage kubectl -n chomage-work-default get deployments,statefulsets,daemonsets,pods
```

For another application, use the HelmRelease’s `spec.targetNamespace` in the last command. Check that `status.observedGeneration` matches `metadata.generation` before relying on the release status. A running Pod can belong to the previous release.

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

## Unrecognized resource types

Check the Application that supplies the [resource definition](../applications/core.md#resource-definitions). For example, if Kubernetes doesn’t recognize `HTTPMessage`, check whether [`greetings`](../../applications/http/#serving-httpmessages) is ready.

```sh
chomage kubectl -n chomage-apps get applications.chomage.dev greetings -o yaml
chomage kubectl -n chomage-apps get ocirepository/chomage-def-greetings kustomization/chomage-def-greetings -o yaml
```

Compare the digest with the Application’s pin or the HelmRelease’s `status.lastAttemptedRevisionDigest`. If Flux applied the definition but cannot sync the declarations, check the `chomage-extension-sync` Role and RoleBinding in `chomage-apps`.

## Chomage is still updating

Run `chomage -v` to follow each component as it rolls out. For a read-only check, use `chomage --plan -v`.

If a required HelmRelease is missing from the bundle, [select a compatible release](update-chomage.md#select-a-release). Check the digest as well as the version. Two builds of the same version can contain different components.

Check whether the cluster has the digest you selected in [Application/chomage](../resources/core/application.md#the-chomage-platform).

```sh
chomage kubectl -n chomage-apps get applications.chomage.dev chomage -o yaml
chomage kubectl -n chomage-sync get ocirepository chomage-platform -o yaml
chomage kubectl -n chomage-sync get kustomizations chomage-crds chomage-platform -o yaml
```

Compare `spec.digest` on the Application with `spec.ref.digest` and the fetched artifact on the OCIRepository. Check that both Kustomizations applied that revision.

If the digest matches but a component is still updating, check its release and Deployment.

```sh
chomage kubectl -n chomage-system get ocirepositories,helmreleases,deployments
chomage kubectl -n chomage-editor get ocirepositories,helmreleases,deployments
chomage kubectl -n chomage-updater get ocirepositories,helmreleases,deployments
```

If Flux reports `Stalled=True`, check whether the failure concerns the current revision. For each Deployment, check that all desired replicas are updated, ready and available. An old Pod can still serve traffic during a failed rollout.

If the update stalls, [recover the update from your workstation](update-chomage.md#if-an-update-stalls).

## Access hasn’t changed

Removing a declaration from Git can leave access in effect until you run `chomage`.

Check `chomage --plan` for the affected [Permission](../resources/editor/permission.md) or [KubernetesAccess](../resources/core/kubernetes-access.md). For [ClusterAccess](../resources/networking/cluster-access.md), look for the control plane and API. [Apply the change](reconcile.md) from your workstation and run the plan again.
