# The Chomage distribution

The official Chomage distribution brings together a compatible set of applications and their resource definitions. The [Application named `chomage`](../resources/core/application.md#the-chomage-platform) selects a release of that distribution by version and digest.

Each release includes the [Chomage operator](../applications/core.md), the [editor](../applications/editor.md) and the [updater](../applications/updater.md). [Flux](../integrations/flux.md#chomage-releases) installs their resource definitions and Helm releases from the same bundle.

## What belongs in core?

Core provides what Chomage needs to set up and recover your infrastructure, establish trust and deploy applications. An application can ship by default without being part of core. For example, the updater checks for new releases, but deploying the version you’ve selected doesn’t depend on it.

## Additional applications

You can deploy [Applications](../resources/core/application.md) from other approved [Registries](../resources/core/registry.md) independently of the Chomage release. Each application runs with the access granted to it.

The goal is for third-party applications to provide their own resource types without changes to Chomage. Today, the instance repository accepts a [fixed set of resources](../resources/README.md), and ordinary [application installers](../resources/core/application.md#chart-requirements) cannot install resource definitions.
