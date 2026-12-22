# Update Chomage

The [Application named `chomage`](../resources/core/application.md#the-chomage-platform) selects the release to run. For your first installation, [choose a release during setup](init.md#choose-a-chomage-release).

## Select a release

Review the release and its source. The bundle includes the [editor](../applications/editor.md), which has access to the Git writer. If you’re upgrading from version 6, [prepare the migration](#upgrading-from-version-6) first.

Update `spec.version` and `spec.digest` together. Use the digest of the Chomage bundle. Run `chomage --validate` and `chomage recovery check`, review the diff, then commit and push to `main`.

If you’ve [delegated deployment](../resources/updater/update-policy.md#platform-authority), the operator can select the new bundle as soon as the change reaches the cluster. Otherwise, review `chomage --plan` and run `chomage`. New privileges require a CLI run in either case.

Check the [platform rollout](diagnose.md#chomage-is-still-updating). Removing the Application leaves the protected releases in place and prevents the CLI from reconciling the platform.

## Upgrading from the combined operator

If your release runs the Network and Permission controllers as part of the operator release, use the CLI that matches the new bundle. Review `chomage --plan` and run `chomage` even if you’ve delegated deployment. The CLI authorizes the two new HelmReleases and moves access to editor grants from the operator to the Permission controller. Your declarations stay the same.

## If an update stalls

Check Git and registry access before changing the selected release. If the operator cannot apply a repair release, take back control of deployment before publishing another digest.

1. Keep the current digest. Disable `Cluster.spec.operator.selfUpdate` and `Cluster.spec.updater.platform` and remove Chomage from any automatic UpdatePolicy. Commit and push those changes.
2. Run `chomage`. Verify that the `chomage-operator-self-update` RoleBinding in `chomage-sync` is absent or has no subjects. An earlier authorized request can still finish while a new revision is being applied.
3. Commit and push a known working version and digest. Run `chomage` again and [verify the rollout](diagnose.md#chomage-is-still-updating).
4. To restore delegation, review and publish a separate edit and run `chomage`.

## Upgrading from version 6

Version 7 changes workload placement and installer grants. Use the CLI matching the 7.0.0 bundle. Before upgrading, record each HelmRelease’s target namespace, installer, storage and data. Verify that you can restore the data.

An existing release stays in its original namespace. If the new placement differs, the operator reports `ReleasePlacementConflict`. **Removing the original Application asks Helm to uninstall it.**

1. Declare a replacement Application under a fresh name in the intended [workload group](../resources/core/application.md#workload-identity). For editor clients, use `namespace: isolated`, update the Permission reference and use `Notify` for updates.
2. Publish the change, review the plan and run `chomage` to establish the new grants.
3. Restore the data and verify the replacement before retiring the old release. Check the old namespace for remaining data, credentials and grants.
4. Run `chomage` to retire obsolete access, then verify the plan. The CLI retires the former provisioner’s access only after its Deployment is gone.
