# Assembling the Chomage distribution

The [distribution](../docs/concepts/distribution.md) defines which components and resource definitions ship together. Each release has a [version](VERSION) and an immutable OCI digest.

- [applications.txt](applications.txt) lists the Applications in the distribution. [components.json](components.json) identifies their components and marks the required Applications.
- Each Application describes its images in `applications/<name>/build.py` and keeps its HelmRelease templates in `applications/<name>/releases/`. For example, the [editor](../applications/editor/releases/) supplies a template for the service and another for its Permission controller.
- The [Application](../applications/core/operator/), [access](../applications/core/access/), [Network](../applications/networking/operator/) and [Permission](../applications/editor/controller/) controllers share a [Dockerfile and Helm chart](../packaging/controller/). Each has its own image, HelmRelease and runtime ServiceAccount in `chomage-system`.
- The [build](../.github/bundle.py) places each selected HelmRelease in `components/<image>.yaml` in the bundle. It takes each definition from `applications/<name>/crds/*.yaml` and places it in `crds/<metadata.name>.yaml`. The CLI uses the same selection for offline validation, grants and rollout checks.
- Bootstrap checks the bundle against the [allowed components and installers](../integrations/flux/resources/platform.go) and the [resource catalog](../configuration/catalog/). Adding a component here does not grant it any privileges.

## Selecting Applications

You can select the updater and editor independently in `applications.txt`. Without the editor, the updater still reports Registry status and checks for new releases. When an automatic update is ready to publish, the [UpdatePolicy](../docs/resources/updater/update-policy.md#status) reports `EditorUnavailable`. Without the updater, you can still select releases in Git.

Omitting the editor also leaves out the Permission controller and its API. The CLI still publishes your edits with `git-bootstrap`. It neither creates nor unlocks `git-writer`. An existing encrypted Key stays in Git. A distribution with the editor requires its own `git-writer` Key.

Core and networking are required. Build the CLI and bundle from the same selection. Changing the selection does not migrate an installed cluster or revoke existing grants.

## Resource definitions

Each file defines one namespaced CRD with a single served and stored version and a required object `spec`. The catalog reads the API group, version, kind, plural and OpenAPI schema from the CRD. A declaration can be validated and edited without a Go type. The owning Application reconciles it. An instance can use [resources supplied by Applications](../docs/resources/core/application.md#resources-supplied-by-an-application) from its own Registries independently of this selection.

See [publishing and promotion](../.github/RELEASING.md) for the release procedure.
