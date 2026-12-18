# Dashboard through Flux

Copy this directory into the instance's watched Kustomize tree and include it as a resource in its parent. The example uses native Flux `OCIRepository` v1 and `HelmRelease` v2 resources. Kustomize generates a ConfigMap from `values.yaml` and rewrites `spec.valuesFrom[].name` when its content changes.

**Replace both synthetic digests before deploying.** The `bbbb…` digest in [chart.yaml](chart.yaml) identifies the published Helm chart manifest. The `aaaa…` digest in [values.yaml](values.yaml) identifies the dashboard container image. Replace the two registry paths, Git URL and Secret name as well. If the chart registry requires authentication, reference a pre-existing registry Secret through `OCIRepository.spec.secretRef.name`.

Use an existing namespace with the dashboard Git Secret and an installer ServiceAccount named `chomage-dashboard-installer`. Adjust the namespace in [kustomization.yaml](kustomization.yaml) to match the parent Flux target. Keep the installer separate from the dashboard's runtime identity.

The parent Flux reconciler needs access to manage ConfigMaps, OCIRepositories and HelmReleases in the target namespace. The Helm installer needs permissions for release storage and for the chart's ServiceAccount, NetworkPolicy and Deployment. The optional [telemetry roles](../chart/README.md#optional-access) can be supplied separately.

Run `kubectl-1.37 kustomize examples` and `helm template chomage-dashboard chart -f examples/values.yaml` from `applications/dashboard` to inspect both stages before committing. For the offline regression suite, run `python3 chart-tests/check.py` with the repository's existing PyYAML dependency.
