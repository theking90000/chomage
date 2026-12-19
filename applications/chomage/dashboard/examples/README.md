# Request an isolated dashboard

[console.yaml](console.yaml) is a single `chomage.dev/v1` RepositoryApplication. Add it anywhere in the instance repository, either as a standalone YAML file or as a document separated by `---` from its neighbors. The resource name `console` identifies this installation regardless of the path.

1. Make the `dashboard` chart at version `1.0.0` available from the OCI repository selected by `Cluster.spec.charts`. Set `spec.chartDigest` to the verified OCI chart manifest digest. The [chart](../chart/) lives in the product repository.
2. **Replace the synthetic image repository and digest** in `spec.values.image` with the published dashboard OCI image and its immutable manifest digest.
3. Use the platform's [runtime access contract](../chart/README.md#platform-contract) to authorize this release separately. The platform provisions the account and supplies the binding and repository reader at reconciliation. `access: read` is the default in the example. Write access requires `access: write`, a dedicated dashboard writer in the Key and a new authorization.

Keep the resource limited to public settings. On a single control plane `values.tolerateControlPlane: true` allows scheduling on the control plane. Verify available memory first. Copying or renaming this document grants no access. The chart requires the platform's binding and reader references to render.

From `applications/chomage/dashboard`, run `python3 chart-tests/check.py` with Helm and PyYAML to lint, package and render these values offline with synthetic platform references.
