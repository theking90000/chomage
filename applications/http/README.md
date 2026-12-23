# HTTP chart

[Install the chart](docs/README.md) to serve public text. The optional [controller](chart/controller.cjs) reads [HTTPMessages](docs/resources/http-message.md) in `chomage-apps`. Flux owns the declarations and installs the [schema](chart/crds/httpmessages.yaml). The controller maintains an in-memory map and has no write access.

## Publish the chart

From the Chomage repository root, replace `registry.example.org/community` with your repository prefix and publish the chart.

```sh
helm package applications/http/chart
helm push http-1.1.0.tgz oci://registry.example.org/community/charts
```

## Offline check

With Helm, PyYAML and Node.js 22 or later installed, run the following command from the product repository root.

```sh
python3 applications/http/chart-tests/check.py
```

The test lints and packages the chart, renders both examples and checks scheduling, isolation, schema validation and message reconciliation. It does not contact a cluster.
