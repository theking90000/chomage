# The Chomage distribution

The official Chomage distribution includes compatible versions of the [Chomage operator](../applications/core.md), the [access controller](../applications/core.md#workload-access), the [Network controller](../applications/networking.md), the [editor](../applications/editor.md) and its [Permission controller](../applications/editor.md#permissions), and the [updater](../applications/updater.md).

The [choice of applications](../../distribution/README.md#selecting-applications) is made when building the distribution. The CLI and the release bundle share that choice.

The [Application named `chomage`](../resources/core/application.md#the-chomage-platform) selects a release by version and digest. [Flux](../integrations/flux.md#chomage-releases) installs the resource definitions and Helm releases from the same bundle.

## What core provides

Core provides the tools to establish trust, set up and recover your infrastructure, and deploy applications.

An application can ship with Chomage without being part of core. For example, the updater checks for new releases, but deploying the version you’ve selected doesn’t depend on it.

## Additional applications

You can deploy [Applications](../resources/core/application.md) from other approved [Registries](../resources/core/registry.md) independently of the Chomage release. Each application runs with the access you grant it.

An application can supply its own [resource definitions](../resources/core/application.md#resources-supplied-by-an-application) in its Helm chart. You can declare these resources alongside the Application in your repository. Flux keeps the definitions in sync with the chart you’ve selected.
