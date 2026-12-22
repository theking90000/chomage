# ApplicationAPI

An ApplicationAPI lets you declare resources provided by an [Application](application.md) in your instance repository. The Application and its ApplicationAPI have the same name.

## Example

The [HTTP chart](../../../applications/http/) provides `HTTPMessage`. Once you’ve declared the Application and its [Registry](registry.md), run the following command.

```sh
chomage create application-api
```

Choose the Application and chart version. The CLI reads the chart’s resource definitions from the Registry and pins the Application to the chart digest. Review the definitions in the Git diff before you approve the change.

Run `chomage --plan` and `chomage` to install the definitions and grant Flux access. You can now commit a message to Git.

```yaml
apiVersion: http.example.org/v1alpha1
kind: HTTPMessage
metadata:
  name: greeting
spec:
  message: Hello from Git
```

The [HTTP example](../../../applications/http/) shows how to let the application serve these messages.

## [Spec](../../../applications/core/crds/applicationapis.yaml)

| Field | Type | Description |
| --- | --- | --- |
| `repository` | string | Full chart path under the Application’s Registry. |
| `digest` | string | OCI manifest digest. Must match the Application’s pin. |
| `definitions` | list of strings | One complete Kubernetes CustomResourceDefinition per entry, as YAML. |
| `controller` | boolean | Optional. Let an isolated Application read and watch its resources in `chomage-apps` and update their status where the API provides a status subresource. Defaults to `false`. |

The CLI verifies the chart when you import it. Subsequent validation and recovery use the definitions committed to Git. **Review changes to these definitions as cluster-wide changes.** Only bootstrap installs them. The editor cannot change an ApplicationAPI.

To grant controller access, set `spec.namespace: isolated` on the Application before installation. Set `spec.controller: true` on the ApplicationAPI, commit and push the change, then run `chomage`. Editing declarations in Git requires a separate [Permission](../editor/permission.md).

## Updates and removal

Run `chomage create application-api` again to choose a new chart version. The CLI proposes the pin and definitions together. Check that the new schema accepts your existing resources. Changing a stored version or resource identity requires a separate migration. Use `Notify` for [update policies](../updater/update-policy.md).

To withdraw an API, remove its declarations and any Permission rules that refer to them. Let Flux finish syncing before you remove the ApplicationAPI. Run `chomage` to withdraw access. Chomage retains the CRDs because deleting one would delete every stored resource of that type. Finish withdrawing access before introducing replacement APIs.

## Publishing an API

Put one namespaced CRD in each `crds/*.yaml` file at the root of your Helm chart. Use a group you control, a single served and stored version, and a structural OpenAPI schema with a required object `spec`. Include only `metadata.name` in the CRD’s metadata. Conversion webhooks are unsupported.

One Application owns each group. Chomage rejects reserved groups and checks for existing providers in the cluster. Each instance can import up to 32 definitions, each at most 256 KiB. The complete ApplicationAPI must fit in a 1 MiB declaration. Chart imports are limited to 4 MiB compressed and 8 MiB uncompressed.
