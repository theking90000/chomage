# Application

An Application describes what you want to deploy in your [Cluster](cluster.md).

When you deploy a Helm chart, the [Chomage operator](../../applications/core.md) keeps the corresponding HelmRelease in sync with your declaration. [Flux](../../integrations/flux.md) installs the chart and reconciles the resources it creates.

Once the CLI has approved the [Registry](registry.md) and prepared the workload namespace, you can deploy, update or remove the application through Git alone.

## Example

The [`welcome` application](../../../applications/http/chart/) serves a message at `/message.txt`.

```yaml
apiVersion: chomage.dev/v1
kind: Application
metadata:
  name: welcome
spec:
  package:
    registry: chomage
    name: charts/http
  version: 1.0.0
  values:
    message: Hello from Git
```

To change the message, edit `spec.values.message` and push the change to `main`.

## [Spec](../../../applications/core/crds/applications.yaml)

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `package.registry` | string | Yes | Name of the Registry. |
| `package.name` | string | Yes | Chart path relative to the Registry’s repository prefix. |
| `version` | string | Yes | Exact version such as `1.0.0` or `1.2.0-rc.1`. |
| `digest` | string | For Chomage | OCI manifest digest, `sha256:` followed by 64 lowercase hexadecimal digits. |
| `values` | object | No | Helm values that override chart defaults. |
| `values.machine` | string | No | Name of a [Machine](machine.md). The chart determines whether this affects scheduling. |
| `namespace` | string | No | Workload group. Defaults to `default`. Use `isolated` for a dedicated namespace. |

Helm uses the Application’s name for the release. Application names and workload group names can contain up to 48 characters.

### Versions and updates

By default, Flux pulls the chart tagged with the declared version. If you pin the chart by digest, Flux pulls that exact artifact even when you change the version.

An [UpdatePolicy](../updater/update-policy.md) can keep the version and digest up to date in Git.

### The Chomage platform

The Application named `chomage` selects the [platform bundle](../../cli/update-chomage.md). Use `releases/chomage` as the package name, specify both the version and digest, and omit `namespace` and `values`.

Run `chomage create registry` to [select the first release](../../cli/init.md#choose-a-chomage-release), then `chomage` to deploy it. You can [delegate subsequent updates](../updater/update-policy.md#platform-authority) to the operator.

## Chart requirements

Choose a chart that can run in a single namespace under the Restricted Pod Security standard. The [installer](../../../integrations/flux/resources/workload.go) can manage workloads, Services and Ingresses there. It cannot grant permissions, install CRDs or manage cluster-wide resources. Chomage configures Helm to skip CRD installation.

## Resources supplied by an Application

The [HTTP chart](../../../applications/http/#serving-httpmessages) provides `HTTPMessage`. You can commit a message and the Application that serves it together.

```yaml
apiVersion: http.example.org/v1alpha1
kind: HTTPMessage
metadata:
  name: greeting
spec:
  message: Hello from Git
```

Run `chomage` to approve the chart path for this Application. **The approval covers resource definitions in future versions of the same chart.** These definitions apply to the whole cluster. Pin the digest if you want to review each release before deploying it.

The [extension controller](../../applications/core.md#resource-definitions) reads the definitions from the chart and keeps them in sync. Once Kubernetes serves the API, the CLI reconciles the grants Flux needs to apply your declarations. Run `chomage` when a new resource requires additional access.

Set `spec.namespace: isolated` before installation to let the Application read and watch its resources in `chomage-apps` and update their status where the API provides a status subresource. Editing declarations in Git requires a separate [Permission](../editor/permission.md).

Before removing the Application, remove its declarations and any Permission rules that refer to them. Let Flux finish syncing, then remove the Application and run `chomage` to withdraw access. Chomage retains the CRDs because deleting one would delete every stored resource of that type. A new Application with the same name cannot take ownership of them.

### Publishing a resource definition

Put one namespaced CRD in each `crds/*.yaml` file at the root of your Helm chart. Use a group you control, a single served and stored version, and a structural OpenAPI schema with a required object `spec`. Include only `metadata.name` in the CRD’s metadata. Conversion webhooks are unsupported.

One Application owns each group. Chomage rejects reserved groups and checks for existing providers in the cluster. Each chart can supply up to 32 definitions, each at most 256 KiB and together at most 1 MiB. The controller reads charts up to 4 MiB compressed and 8 MiB uncompressed.

Check that the new schema accepts your existing resources before updating the chart. Changing a stored version or resource identity requires a separate migration.

## Workload identity

Applications in the same group share a Kubernetes namespace and can use one another’s [credentials and storage](https://kubernetes.io/docs/concepts/security/rbac-good-practices/#workload-creation).

| `namespace` | Kubernetes namespace |
| --- | --- |
| Omitted or `default` | `chomage-work-default` |
| A group such as `monitoring` | `chomage-work-monitoring` |
| `isolated` | `chomage-app-<application name>` |

Run `chomage` to establish a new group or an isolated Application. Each isolated Application gets its own runtime identity. Only these Applications can receive [editor permissions](../editor/permission.md).

You cannot change `namespace` after installation. [Moving a release](https://fluxcd.io/flux/components/helm/helmreleases/#target-namespace) requires a separate installation and data migration.

Removing an ordinary Application from Git asks Helm to uninstall it. Chomage retains the namespace. Check the chart’s data retention policy before uninstalling.

After the last release in a non-default group has been uninstalled, run `chomage` to remove the group’s installer and grants. Review any remaining data before reusing the group name.

## Status

`Ready=True` means Flux has deployed the declared release. If an update is blocked, the previous release can continue serving. The `Ready` condition’s reason tells you what is holding up the update.
