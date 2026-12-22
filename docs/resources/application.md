# Application

An Application selects a Helm chart from a [Registry](registry.md) and supplies the values that configure the release.

The Chomage operator keeps the corresponding HelmRelease in sync with the Application. Flux uses Helm to install the chart and reconcile the deployed resources.

Once the CLI has approved the Registry and prepared the workload namespace, you can deploy, update or remove the application through Git alone.

## Example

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

To change the message that [`welcome`](../../applications/catalog/http/chart/) serves at `/message.txt`, edit `spec.values.message` and push the change to `main`.

## Spec

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `package.registry` | string | Yes | Name of the Registry. |
| `package.name` | string | Yes | Chart path relative to the Registry’s repository prefix. |
| `version` | string | Yes | Exact version such as `1.0.0` or `1.2.0-rc.1`. |
| `digest` | string | For Chomage itself | OCI manifest digest, `sha256:` followed by 64 lowercase hexadecimal digits. |
| `values` | object | No | Helm values that override chart defaults. |
| `values.machine` | string | No | Name of a [Machine](machine.md). The chart determines whether this affects scheduling. |
| `namespace` | string | No | Workload group. Defaults to `default`. Use `isolated` for a dedicated namespace. |

Helm uses the Application’s name for the release. Application names and workload group names can contain up to 48 characters.

### Versions and updates

By default, Flux pulls the chart tagged with the declared version. If you pin the chart by digest, Flux pulls that exact artifact even when you change the version.

An [UpdatePolicy](update-policy.md) can keep the version and digest up to date in Git.

## Workload identity

Applications in the same group share a Kubernetes namespace and can use one another’s [credentials and storage](https://kubernetes.io/docs/concepts/security/rbac-good-practices/#workload-creation).

| `namespace` | Kubernetes namespace |
| --- | --- |
| Omitted or `default` | `chomage-work-default` |
| A group such as `monitoring` | `chomage-work-monitoring` |
| `isolated` | `chomage-app-<application name>` |

Run `chomage` to establish a new group or an isolated Application. Each isolated Application gets its own runtime identity. Only these Applications can receive [editor permissions](permission.md).

You cannot change `namespace` after installation. [Moving a release](https://fluxcd.io/flux/components/helm/helmreleases/#target-namespace) requires a separate installation and data migration.

Removing an ordinary Application from Git asks Helm to uninstall it. Chomage retains the namespace. Check the chart’s data retention policy before uninstalling.

See [Application provisioning](../gitops.md#application-provisioning) for the permissions available to charts.

## Chomage itself

The Application name `chomage` is reserved for the [platform bundle](../gitops.md#platform-updates). Its version and digest select the release that supplies the resource definitions, operator, editor and updater. Omit `namespace` and `values`.

Run `chomage create registry` to [select the first release](../gitops.md#registry). To declare it yourself, set `package.registry` to your Registry’s name, `package.name` to `releases/chomage` and use the published version and digest.

Run `chomage` to deploy the selected release. You can [delegate subsequent updates](update-policy.md#platform-authority) to the operator.

## Status

`Ready=True` means the release matches the current declaration and Flux reports it ready. For Chomage itself, the operator checks that Flux has applied the selected bundle.

If an update is blocked, the previous release can continue serving. Check the `Ready` reason to see what the new release needs. For example, `RegistryUnapproved` means the CLI still needs to approve the Registry.
