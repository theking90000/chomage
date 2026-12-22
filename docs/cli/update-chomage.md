# Update Chomage

The [Application named `chomage`](../resources/core/application.md#the-chomage-platform) selects the release to run. For your first installation, [choose a release during setup](init.md#choose-a-chomage-release).

## Select a release

Review the release and its source. The bundle includes the [editor](../applications/editor.md), which has access to the Git writer. If you’re upgrading to version 8, [review the API group changes](#upgrading-to-version-8) first.

Update `spec.version` and `spec.digest` together. Use the digest of the Chomage bundle. Run `chomage --validate` and `chomage recovery check`, review the diff, then commit and push to `main`.

Before installing a new bundle, `chomage --plan` and `chomage` check its resource definitions and HelmReleases against the CLI. Your workstation needs read access to the Registry for this check. Once Flux has applied the selected digest, the CLI can check the releases in the cluster.

If you’ve [delegated deployment](../resources/updater/update-policy.md#platform-authority), the operator can select the new bundle as soon as the change reaches the cluster. Otherwise, review `chomage --plan` and run `chomage`. New privileges require a CLI run in either case.

Check the [platform rollout](diagnose.md#chomage-is-still-updating). Removing the Application leaves the protected releases in place and prevents the CLI from reconciling the platform.

## Upgrading to version 8

Version 8 moves five resources into separate API groups. Core resources keep `chomage.dev/v1`.

| Resources | `apiVersion` |
| --- | --- |
| Network, NetworkMember, ClusterAccess | `networking.chomage.dev/v1` |
| Permission | `editor.chomage.dev/v1` |
| UpdatePolicy | `updater.chomage.dev/v1` |

**Version 8 requires a fresh installation or a separately planned migration.** Kubernetes treats each resource in its new group as a different object. The CLI refuses the previous grants. Before migrating, check which controllers own the existing resources and verify that you can restore your data.

If you used an earlier candidate, include existing workload identities, grants and CRDs in your migration plan. [Flux now reconciles the definitions](../applications/core.md#resource-definitions) from the chart. The [access controller](../applications/core.md#workload-access) manages the workload namespaces and grants previously managed by the CLI.

Update the declarations and set each [Permission rule](../resources/editor/permission.md#rules) to the API group of the resources it covers. Split rules that cover several groups. Use the CLI matching the 8.0.0 bundle to validate the revised checkout.

Remove `spec.updater` from the Cluster and `spec.allowPlatformUpdate` from any UpdatePolicy that still has it. **Every automatic UpdatePolicy that includes `chomage` now requests permission to change the Chomage release in Git**, even if you previously left that permission disabled. If you only want notifications, use `Notify` for `chomage`. [Review the policy](../resources/updater/update-policy.md#platform-authority) before running `chomage` to reconcile the grant.

If you use the [editor API](../../applications/editor/README.md#one-edit), include the group in resource paths and transaction operations. The dashboard ships separately and needs a matching update to publish edits.

## If an update stalls

Check Git and registry access before changing the selected release. If the operator cannot apply a repair release, take back control of deployment before publishing another digest. The CLI can revoke update permissions even when it reports that the installed bundle is incompatible.

1. Keep the current digest. Disable `Cluster.spec.operator.selfUpdate`. Remove `chomage` from any automatic UpdatePolicy. If it is the only target, switch the policy to `Notify`. Commit and push those changes.
2. Run `chomage`. Verify that the `chomage-operator-self-update` RoleBinding in `chomage-sync` is absent or has no subjects. An earlier authorized request can still finish while a new revision is being applied.
3. Commit and push a known working version and digest. Run `chomage` again and [verify the rollout](diagnose.md#chomage-is-still-updating).
4. To restore delegation, review and publish a separate edit and run `chomage`.
