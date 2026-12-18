# Deploy the dashboard as an Application

[console.yaml](console.yaml) is a single `chomage.dev/v1` Application. Add it anywhere in the instance repository, either as a standalone YAML file or as a document separated by `---` from its neighbors. The resource name `console` identifies this installation regardless of the path.

1. Make the `dashboard` chart at version `1.0.0` available from the chart repository selected by the Cluster. The [chart](../chart/) lives in the product repository.
2. **Replace the synthetic image repository and digest** in `spec.values.image` with the published dashboard OCI image and its immutable manifest digest.
3. Use the platform's [runtime access contract](../chart/README.md#platform-contract) to authorize this release separately. The platform provisions the account and supplies the binding and repository reader at reconciliation. Write access requires a separate grant.

Keep the Application limited to public settings. Copying or renaming this document grants no access. The chart requires the platform's binding and reader references to render.

From `applications/dashboard`, run `python3 chart-tests/check.py` with Helm and PyYAML to lint, package and render these values offline with synthetic platform references.
