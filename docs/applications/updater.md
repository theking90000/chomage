# Updater

The updater looks for new releases of your [Applications](../resources/core/application.md) that match your [UpdatePolicies](../resources/updater/update-policy.md).

For each [Registry](../resources/core/registry.md#status), the updater reports whether you’ve approved it and supplied any required credentials.

For each Application the policy covers, the updater derives an `ImageRepository` and an `ImagePolicy` in `chomage-apps`. The Flux image reflector scans the approved Registry at the interval you’ve chosen and selects the tag and digest that match the policy.

For example, [`welcome-updates`](../resources/updater/update-policy.md#example) follows stable releases in the `1.x` series. If `welcome` is at `1.0.0` and its Registry offers `1.1.0` and `2.0.0`, Flux selects `1.1.0`.

The updater checks the release metadata at the selected digest and reports the available release in the [policy’s status](../resources/updater/update-policy.md#status). With automatic updates enabled, it also asks the [editor](editor.md) to commit the new version and digest to Git once the current release is ready.

When upgrading an existing cluster to the first release with the image reflector, run the matching `chomage` CLI before changing the platform pin. It reconciles the two Flux resource definitions and the permissions the updater and reflector need.
