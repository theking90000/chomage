# Grafana

Build dashboards in Grafana and keep them on a persistent volume. This
Package runs one Grafana instance per cluster with SQLite. Add data sources
and dashboards in the UI or [publish ConfigMaps](discovery.md). [Metrics](../metrics.md) is optional.

**By default Grafana watches ConfigMaps in every namespace.** Anyone who
can publish them can configure Grafana. On a shared cluster, set
[`discoveryNamespaces`](discovery.md#choose-trusted-publishers) before
publishing or upgrading the Package.

## Choose how people sign in

| `ingress.domain` | `adminPasswordRef` | Result |
| --- | --- | --- |
| Dedicated hostname | Omitted | SSO only. Grafana waits for the OIDC Secret. |
| Dedicated hostname | Provided | Local password sign-in and optional SSO. |
| Empty or omitted | Provided | Internal access with local password sign-in. |

Choose a hostname or a local password, or both. Without a local password,
install [SSO](../sso/README.md) first and plan who will have
[server administration rights](#grant-access-with-pocket-id). An SSO outage
blocks new sign-ins in this mode.

## Install

Before installing or upgrading, allow 120m CPU and 384 MiB of memory on
one node. Grafana requests 100m CPU and 256 MiB. Each discovery sidecar
requests 10m CPU and 64 MiB. These are scheduling requests. Usage can
exceed them. Setting `discoveryNamespaces: []` removes both sidecars and
disables discovery.

Kubernetes schedules against requests, so a Pod can stay Pending even
when the node looks idle. With [Portable Storage](../portable-storage/README.md#scheduling-and-movement),
an attached volume can also restrict placement to its current node.
Check the Pod events for `Insufficient memory` before changing storage.

Run the helper in your cluster repository.

```sh
chomage add grafana
```

Choose the chart repository and tag, a filesystem [StorageClass](../storage/README.md)
that supports ReadWriteOnce and an optional HTTPS hostname. With a hostname,
select an [Edge](../edge/README.md). The helper defaults to SSO only and
asks whether to allow local passwords too. Leave the hostname empty for
internal access with a local password.

Select the encryption [Credential](../../credentials.md) and, for local
sign-in, a separate password Credential. The helper offers to generate
missing values and encrypt them for you and the cluster operator.
**When restoring a database, stop if the original encryption key is missing.**
Review the commit and publish it to the tracked branch. Run `chomage doctor`
to check the references in your checkout.

For YAML, follow the [Repository and digest instructions](../README.md#declare-a-package-in-yaml).
This example requires SSO. Replace the digest, storage class, hostname and
Credential name. The operator must be able to decrypt the Credential.

```yaml package
apiVersion: packages.chomage.dev/v1
kind: Package
metadata: {name: grafana}
spec:
  repositoryRef: {name: official}
  chart: grafana
  digest: "sha256:<64 hexadecimal characters>"
  values:
    storageClassName: local-ssd
    credentialsRef: {name: grafana-encryption}
    ingress:
      domain: grafana.example.com
```

### Package settings

- `discoveryNamespaces` defaults to `[ALL]` for cluster-wide discovery. List
  trusted namespaces to restrict access or use `[]` to disable the
  [dashboard and data source sidecars](discovery.md).
- `storageClassName` is required for the 5 GiB SQLite volume.
- `credentialsRef.name` is required. It supplies the stable key for
  encrypting data source credentials.
- `ingress.domain` defaults to an empty string. A dedicated lowercase DNS
  hostname without a scheme, port, path or wildcard publishes an
  [HTTPRoute](../ingress/http-route.md) and an
  [SSO ConfigMap](../sso/oidc-client.md#register-before-installing-sso).
  Wait for DNS and the certificate before using the HTTPS URL.
- `ingress.edge` defaults to `internet`.
- `adminPasswordRef.name` enables local sign-in and supplies the initial
  administrator password for a new database. Omit the entire reference
  for SSO only. Chomage delivers the requested keys through the
  [annotated Secret](../../resources/packages.chomage.dev/package.md#annotated-secrets)
  `chomage-grafana/grafana-security`.

## Customize the home page

The default home page lists up to 100 dashboards tagged `chomage` that
the signed-in user can view, plus their starred and recently viewed
dashboards. Installed Packages without a dashboard do not appear. The
home page works without a data source. Use **Browse all dashboards**
to find untagged dashboards.

To change the default appearance, add these settings under `spec.values`
in the Grafana Package.

```yaml
theme: system
home:
  title: My homelab
```

- `theme` defaults to `dark`. Choose `light` for a light theme or
  `system` to follow the browser preference.
- `home.enabled` defaults to `true`. Set it to `false` to use Grafana's own
  home page. Dashboard discovery continues independently.
- `home.title` defaults to `Chomage`. Use a nonblank title of up to 120
  characters.

Grafana preferences can override these defaults. If the application list
is empty, check the dashboard's [tag and discovery scope](discovery.md#publish-a-dashboard),
then reopen the home page. The [Metrics dashboard](../metrics.md#view-metrics-in-grafana)
appears as **Prometheus overview** when available.

## Grant access with Pocket ID

**The `server_admin` permission grants control of the entire Grafana server.**
The Package advertises `grafana` when a hostname is set. For an existing
installation, [upgrade SSO first](../sso/README.md#upgrade-existing-grants).
Only use [logical grants](../sso/sso-group.md#choose-the-client) when you
trust all client publishers. Otherwise use
`clientRef: {namespace: chomage-grafana, name: grafana}` instead of `client`.

Use a dedicated [SSOGroup](../sso/sso-group.md) and review any existing
members before publishing. Pocket ID can adopt a group with the same name.

```yaml
apiVersion: sso.chomage.dev/v1
kind: SSOGroup
metadata: {name: grafana-operators, namespace: chomage-system}
spec:
  displayName: Grafana operators
  grants:
    - client: grafana
      permissions: [server_admin]
```

Add a trusted operator to the group in Pocket ID. Sign in with SSO in a
private window and check that server administration is available. Grafana
selects the highest recognized permission at sign-in.

| Permission | Access |
| --- | --- |
| `server_admin` | Grafana server administrator and organization Admin |
| `admin` | Organization Admin only |
| `write` | Editor |
| `read` | Viewer |

Without a recognized grant, SSO sign-in fails. Removing a grant does not
end existing Grafana sessions. Revoke active sessions separately if needed.

**Transfer server administration before removing the last administrator.**
Grant `server_admin` to a second trusted person and have them sign in and
verify server access first. The [reload identity](discovery.md#check-synchronization) can
count as a server administrator. Keep a human administrator too. Grafana
refuses to demote its last server
administrator. If that person returns with only a lower grant, their login
can fail until another server administrator exists.

Grafana reads `grafana-oidc` at startup. In SSO-only mode the Pod waits
for the Secret and fails to start if any required field is empty. With local
passwords enabled, Grafana starts without SSO if the Secret is missing or
incomplete. If credentials arrive after startup or change, restart Grafana
once the client is ready. This briefly interrupts service.

```sh
kubectl -n chomage-grafana wait --for=condition=Ready oidcclient/grafana --timeout=2m
kubectl -n chomage-grafana rollout restart deployment/grafana
kubectl -n chomage-grafana rollout status deployment/grafana
```

## Local sign-in and changing modes

To allow local passwords, add this under `spec.values` and supply the
referenced Credential. Keep the hostname for hybrid access or omit it
to withdraw the route and SSO registration.

```yaml
adminPasswordRef: {name: grafana-admin}
```

For a new database, use [administrative access](../../access.md) to
retrieve the initial password in a private terminal.

```sh
kubectl -n chomage-grafana get secret grafana-security -o jsonpath='{.data.admin-password}' | base64 -d
echo
```

Sign in as `admin` over HTTPS. For internal access, run
`kubectl -n chomage-grafana port-forward service/grafana 3000:3000`
and open http://localhost:3000. Change the password and store it securely.

Before removing `adminPasswordRef`, verify a fresh SSO login with
`server_admin`. The next rollout disables password sign-in and HTTP Basic
authentication. Existing accounts and sessions can remain in SQLite.
Removing the annotation also leaves previously delivered password bytes
in the Secret. Restrict access to it.

Adding or changing the password Credential does not reset a stored password
or guarantee a local administrator on an existing database. Verify local
access before withdrawing SSO.

## Back up and restore

Back up the `grafana-data` claim, encrypted Credentials and the means to
decrypt them. Uninstalling retains the namespace and claim. The Package
recreates the Secret from the Credentials on reinstall. Restore the volume
and the original Credentials first. Replacing the encryption key breaks
access to saved data source credentials. Changing the storage class
requires a data migration.
