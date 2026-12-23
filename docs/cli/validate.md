# Check your YAML before committing

```sh
chomage --validate
```

Chomage checks the declarations in your working directory together, including changes you haven’t committed. It reads `.yaml` files in subdirectories and recognizes multiple documents separated by `---`.

For example, if you rename a [Machine](../resources/core/machine.md), the check catches a [ClusterMember](../resources/core/cluster-member.md) that still refers to its old name.

Validation runs offline without your master password. A new instance can pass before you’ve declared a control plane. Use [`chomage --plan`](plan.md) to see what you still need for installation.

To check another directory, use `chomage --config ./workshop --validate`. For a machine-readable result, add `--json`.

## Resources supplied by an Application

You can validate a checkout before the cluster has installed an [Application’s resource definitions](../resources/core/application.md#resources-supplied-by-an-application). The CLI checks the structure of each declaration and lists the schemas it couldn’t check under `deferredSchemas` in the JSON report.

To check the contents of `spec` and the resources named in [Permission](../resources/editor/permission.md) rules, point `--schemas` at a local copy of the chart’s definitions.

```sh
chomage --validate --schemas /path/to/chart/crds
```

You can supply a single CRD file or a directory with one CRD per `.yaml` file. With `--schemas`, every resource you use must have a definition.

For example, without a local schema the CLI lists `http.example.org/v1alpha1 HTTPMessage` as deferred. With the [HTTP definition](../../applications/http/chart/crds/httpmessages.yaml), it rejects an unknown field such as `spec.typo` or a boolean in `spec.message`.

A successful schema check means the spec passes the supported OpenAPI checks in the supplied definition. Local files cannot install an API, approve its publisher or grant access. The online editor requires a verified, established definition for each external resource it edits and checks the caller’s permissions separately. An unrelated pending API can stay in the checkout. The owning Application still checks domain rules and dependencies before applying a change.
