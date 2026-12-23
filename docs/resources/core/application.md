# Application

An Application describes what to deploy in your [Cluster](cluster.md), which version to use and how to configure it.

Once you’ve approved its [Registry](registry.md) with `chomage`, you can deploy, update or remove the Application by pushing changes to `main`.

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
| `namespace` | string | No | Group of Applications that share a namespace. Defaults to `default`. Use `isolated` for a dedicated namespace. |

Helm uses the Application’s name for the release. Application and group names can contain up to 48 characters.

### Versions and updates

Use `spec.version` to choose a release. If you also pin a digest, changing the version alone won’t deploy a different chart.

An [UpdatePolicy](../updater/update-policy.md) can keep the version and digest up to date in Git.

### The Chomage platform

The Application named `chomage` selects the [Chomage release](../../cli/update-chomage.md). Set `package.name` to `releases/chomage`, specify both the version and digest, and omit `namespace` and `values`.

## Chart requirements

Choose a Helm chart that can run in a single namespace under the Restricted Pod Security standard without granting itself permissions or managing cluster-wide resources.

## Resources supplied by an Application

Applications can extend Chomage with new kinds of resources.

For example, an HTTP application could introduce an `HTTPMessage` resource that lets you publish messages directly from your Git repository.

```yaml
apiVersion: http.example.org/v1alpha1
kind: HTTPMessage
metadata:
  name: greeting
spec:
  message: Hello from Git
```

You can declare these resources alongside the Application that provides them, just like any other Chomage resource.

If you publish your own Helm chart, put each resource definition in a separate `crds/*.yaml` file at the root of your chart.

Use a group you control. A single-label group under `chomage.dev` requires [explicit Registry delegation](registry.md#delegating-an-api-group) to this package. The chart must provide namespaced CRDs with one served storage version and no conversion webhook. The provider needs `namespace: isolated` for automatic read and status access to its resources. Offline validation reports deferred checks when no schema is available. Local schemas never authorize installation or access.

Choose a delegated package before installing it. A deployed release cannot switch into or out of a delegated package in place. Flux retains the CRDs after uninstall. [Review ownership and recovery](registry.md#withdrawal-and-reinstallation) before replacing the provider.

## Application isolation

By default, Applications share a Kubernetes namespace and can access one another’s [credentials and storage](https://kubernetes.io/docs/concepts/security/rbac-good-practices/#workload-creation).

Set `spec.namespace` to the same group name, such as `monitoring`, to group related Applications together. Use `isolated` to give an Application its own namespace. Only isolated Applications can receive [editor permissions](../editor/permission.md).

Choose the group before installation. Moving an Application later requires a new installation and data migration.

## Status

`Ready=True` means the declared release is deployed and its resource definitions are in sync. If an update is blocked, the previous release can continue serving. [Check the reason](../../cli/diagnose.md#an-application-still-serves-the-old-release) on the `Ready` condition to find out why.
