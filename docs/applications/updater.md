# Updater

The updater looks for new releases of your [Applications](../resources/core/application.md) that match your [UpdatePolicies](../resources/updater/update-policy.md).

For each [Registry](../resources/core/registry.md#status), the updater reports whether you’ve approved it and supplied any required credentials. It searches approved Registries and compares the selected release with the one you’ve declared.

For example, [`welcome-updates`](../resources/updater/update-policy.md#example) follows stable releases in the `1.x` series. If `welcome` is at `1.0.0` and its Registry offers `1.1.0` and `2.0.0`, the updater selects `1.1.0`.

The updater reports the available release in the [policy’s status](../resources/updater/update-policy.md#status). With automatic updates enabled, it also asks the [editor](editor.md) to commit the new version and digest to Git once the current release is ready.
