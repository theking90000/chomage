# Updater

The updater checks your [Applications](../resources/core/application.md) for new releases. You choose how often to check, which versions to follow and whether to apply updates automatically.

For example, the [`welcome-updates` policy](../resources/updater/update-policy.md#example) checks every 12 hours for stable releases in the `1.x` series. If you’re running `1.0.0` and both `1.1.0` and `2.0.0` are available, the updater selects `1.1.0`.

Your [UpdatePolicy](../resources/updater/update-policy.md) determines what happens next.

- `Notify` shows the available release in the [policy’s status](../resources/updater/update-policy.md#status). You decide when to update.
- `Automatic` also asks the [editor](editor.md) to commit the new version and digest to Git once the current release is ready.

If the updater can’t check for releases, look at the [Registry’s status](../resources/core/registry.md#status) to see whether you’ve approved it and supplied the required credentials.
