# Registry

A Registry is a source of OCI packages. Several [Applications](application.md) can share the same Registry.

Run `chomage` to approve the Registry. Flux can then pull charts from it and the updater can check for new releases.

**Approval covers all charts under the repository prefix, including future releases.** When you declare an [Application](application.md), Flux can install the [resource definitions it supplies](application.md#resources-supplied-by-an-application) across the cluster. Choose a prefix you trust for that purpose.

## Example

```yaml
apiVersion: chomage.dev/v1
kind: Registry
metadata:
  name: chomage
spec:
  repository: ghcr.io/theking90000/chomage
```

For the [`welcome` Application](application.md#example), Chomage combines the repository prefix with `charts/http`. Flux pulls the chart from `ghcr.io/theking90000/chomage/charts/http`.

## [Spec](../../../applications/core/crds/registries.yaml)

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `repository` | string | Yes | Registry host with an optional port and path prefix, without a scheme, tag or digest. |
| `credential` | string | No | Name of a [Key](key.md) of type `registry` for the same host and port. Omit for anonymous pulls. |
| `runtimeRules` | array | No | Nonempty list of Kubernetes read rules that limit the [runtime access](#runtime-access) charts under this repository prefix can request. |
| `apiGroups` | map | No | Up to 64 unused single-label subgroups of `chomage.dev`, each mapped to the exact relative package path allowed to supply its definitions. |

Every ordinary Application can use an approved Registry. Use a read-only credential scoped to the packages you intend to share. Configure [private container image pulls](https://kubernetes.io/docs/concepts/containers/images/#specifying-imagepullsecrets-on-a-pod) separately through the chart.

Approval covers the repository prefix and the credential reference. To change either, declare a new Registry and approve it before switching Applications. To rotate the credential under the same Key or withdraw a Registry, update Git and run `chomage`.

## Runtime access

Use `spec.runtimeRules` to set the maximum Kubernetes read access any chart under the Registry’s repository prefix can request. Supply a nonempty list of rules.

```yaml
spec:
  runtimeRules:
    - apiGroups: ["chomage.dev"]
      resources: ["machines"]
      verbs: ["get", "list", "watch"]
```

Run `chomage` to approve these rules once for the repository prefix. Run it again whenever you change the rules. You can then install or update an Application within those limits with a Git change alone.

Chomage grants only the reads the chart requests, and only to the isolated Application’s runtime ServiceAccount, which is tied to the Application’s UID. Chomage revokes access automatically when an update drops a request or you remove the Application. Registry approval grants neither editor access nor credentials.

## Delegating an API group

Ordinary approval leaves every group under `chomage.dev` reserved. For example, a publisher of a DNS chart could request this additional delegation in the instance checkout.

```yaml
apiVersion: chomage.dev/v1
kind: Registry
metadata:
  name: packages
spec:
  repository: registry.example.org/project
  apiGroups:
    dns.chomage.dev: charts/dns
```

Only `oci://registry.example.org/project/charts/dns` under `Registry/packages` can supply definitions for `dns.chomage.dev`. This authority covers future releases of that package. Choose a publisher you trust and pin the Application digest when you need an immutable release. Registry names carry no special privileges.

The apex, `networking.chomage.dev`, `editor.chomage.dev`, `updater.chomage.dev` and `git.chomage.dev` remain reserved in every distribution. Kubernetes and Flux groups remain protected. A group can have only one delegation, and a delegated package can have only one installed Application. Its root chart definitions must all use its delegated groups.

1. Edit the Registry directly in your trusted instance checkout. Commit and push the Registry, the [Application](application.md#resources-supplied-by-an-application) and any declarations for its API. They can share one commit.
2. Run `chomage --plan`. Check the group, Registry and complete chart URL. Bootstrap checks existing CRDs and aggregated APIs across the group. An unavailable or incomplete inventory blocks approval.
3. Run `chomage` to approve the delegation. Before granting the dedicated installer access, bootstrap checks that Kubernetes rejects a dry run claiming the publisher label and accepts the same definition without it. If admission is still propagating, rerun `chomage`. Flux installs definitions from the selected chart digest under the dedicated identity. The access controller waits for established definitions in the current provider’s verified Flux inventory before granting access.

### Withdrawal and reinstallation

First remove the declarations, editor grants and other consumers. Wait for Flux to prune declarations and for the provider to finish any external cleanup. Then remove the Application and verify its release and definition sync have retired. Remove the mapping, review `chomage --plan` and run `chomage`. Withdrawing approval also withdraws the right to prune, so withdrawing it early can leave declarations behind. Bootstrap removes the obsolete installer binding and account. Flux retains the CRDs and any stored resources.

Use the same Application for upgrades. A replacement Application has a new UID and cannot take over retained definitions, even under the same name and Registry. Reassigning an occupied group is blocked.

For a planned reinstall on the same cluster, retain the original delegation. Back up the definitions and stored resources. Have a cluster administrator verify the old release and writers are gone, the replacement uses the same Application name and approved package, and its pinned definitions are compatible with all retained data. Review every CRD’s instance, publisher, previous Application UID and Flux ownership. Only after these checks may the administrator explicitly change the `chomage.dev/application-uid` label to the replacement UID, with preconditions on the CRD UID, resource version and old label. Verify the resulting Flux inventory and grants. Chomage never performs this transfer automatically.

If the delegation was already withdrawn, or ownership cannot be proven, keep the retained data intact. Restore from trusted Git and backups on a clean cluster with an unused group, or arrange a separate administrator-reviewed migration. Deleting a CRD destroys its stored resources.

## Status

The updater checks each Registry even when no Application uses it. `Ready=True` means the repository is approved and any required credentials have passed the updater’s local checks. The registry can still be unreachable or deny access to a particular package.
