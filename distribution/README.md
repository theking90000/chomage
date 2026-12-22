# Assembling the Chomage distribution

The [distribution](../docs/concepts/distribution.md) selects the components and schemas that ship together. Each release has a [version](VERSION) and an immutable OCI digest.

- [components/](components/) contains the HelmReleases. The [core operator](../applications/core/) still publishes its chart and image as `operator`. It also runs the Permission and Network controllers.
- [crds/](crds/) links to each selected Application’s schema directory. The [build](../.github/platform.py) copies the YAML files into a single `crds/` directory in the bundle. Each filename and CRD name must be unique.
- Bootstrap checks the bundle against the [allowed components and installers](../integrations/flux/resources/platform.go) and [resource kinds](../configuration/intent/kinds.go). Selecting a component here cannot grant it new privileges.

See [publishing and promotion](../.github/RELEASING.md) for the release procedure.
