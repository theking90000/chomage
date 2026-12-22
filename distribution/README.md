# Assembling the Chomage distribution

The [distribution](../docs/concepts/distribution.md) defines which components and resource definitions ship together. Each release has a [version](VERSION) and an immutable OCI digest.

- [components/](components/) contains the HelmReleases. The [Application](../applications/core/operator/), [extension](../applications/core/extensions/), [Network](../applications/networking/operator/) and [Permission](../applications/editor/controller/) controllers share the [operator chart](operator/chart/). Each has its own image, HelmRelease and runtime ServiceAccount in `chomage-system`.
- [crds/owners.txt](crds/owners.txt) lists the Applications that supply resource definitions. The [build](../.github/platform.py) packages each selected `applications/<name>/crds/*.yaml` as `crds/<metadata.name>.yaml`. The binaries embed the same definitions for offline validation.
- Bootstrap checks the bundle against the [allowed components and installers](../integrations/flux/resources/platform.go) and the [resource catalog](../configuration/catalog/). Adding a component here does not grant it any privileges.

Each file defines one namespaced CRD with a single served and stored version and a required object `spec`. The catalog reads the API group, version, kind, plural and OpenAPI schema from the CRD. A declaration can be validated and edited without a Go type. The owning Application reconciles it. An instance can use [resources supplied by Applications](../docs/resources/core/application.md#resources-supplied-by-an-application) from its own Registries independently of this selection.

See [publishing and promotion](../.github/RELEASING.md) for the release procedure.
