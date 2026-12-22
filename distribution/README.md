# Assembling the Chomage distribution

The [distribution](../docs/concepts/distribution.md) defines which components and resource definitions ship together. Each release has a [version](VERSION) and an immutable OCI digest.

- [components/](components/) contains the HelmReleases. The [Application](../applications/core/operator/), [Network](../applications/networking/operator/) and [Permission](../applications/editor/controller/) controllers share the [operator chart](operator/chart/). Each has its own image, HelmRelease and runtime ServiceAccount in `chomage-system`.
- [crds/](crds/) contains a link to each selected Application’s resource definitions. The [build](../.github/platform.py) copies the YAML files into a single `crds/` directory in the bundle. Each filename and CRD name must be unique.
- Bootstrap checks the bundle against the [allowed components and installers](../integrations/flux/resources/platform.go) and [resource kinds](../configuration/intent/kinds.go). Adding a component here does not grant it any privileges.

See [publishing and promotion](../.github/RELEASING.md) for the release procedure.
