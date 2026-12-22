# Updater

The updater looks for new releases of your [Applications](../resources/application.md) in the [Registries](../resources/registry.md#status) you’ve approved. Your [UpdatePolicy](../resources/update-policy.md) determines which releases to consider and whether to update the application automatically.

For example, [`welcome-updates`](../resources/update-policy.md#example) follows stable releases in the `1.x` series. If `welcome` is at `1.0.0` and its Registry offers `1.1.0` and `2.0.0`, the updater selects `1.1.0`.

With `Notify`, the updater reports the available release in the policy’s [status](../resources/update-policy.md#status). With `Automatic`, it also asks the [editor](editor.md) to commit the version and digest to Git once the current release is ready.

The update then follows the same path as an edit you make yourself. If you rebuild the cluster, [Flux](flux.md) can deploy the release recorded in Git without having to select a version again.

## Updating Chomage

You can [authorize the updater](../resources/update-policy.md#platform-authority) to select a new Chomage release in Git and still decide when to deploy it. Run `chomage` to apply the selection, or delegate that step to the [operator](operator.md).
