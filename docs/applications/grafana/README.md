# Grafana

Build dashboards in Grafana and keep them on a persistent volume. This
Package runs one Grafana instance per cluster with SQLite. Add data sources
and dashboards in the UI. [Metrics](../metrics.md) is optional.

## Install

Run the helper in your cluster repository.

```sh
chomage add grafana
```

Choose the chart repository and tag, a filesystem [StorageClass](../storage/README.md)
that supports ReadWriteOnce and an optional HTTPS hostname. Leave the hostname
empty for internal access. With a hostname, choose an [Edge](../edge/README.md).

Select two different [Credentials](../../credentials.md). The helper offers
to generate missing values and encrypt them for you and the cluster operator.
**When restoring a database, stop if the original encryption key is missing.**
Review the commit and publish it to the tracked branch. Run `chomage doctor`
to check the references in your checkout.

For YAML, follow the [Repository and digest instructions](../README.md#declare-a-package-in-yaml).
Replace the digest, storage class and Credential names. Both Credentials
must already exist and be readable by the operator.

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
    adminPasswordRef: {name: grafana-admin}
```

The three settings above are required. Chomage fills the
[annotated Secret](../../resources/packages.chomage.dev/package.md#annotated-secrets)
`chomage-grafana/grafana-security`. Grafana waits for both keys before starting.

- `credentialsRef.name` supplies the stable key for encrypting data source credentials.
- `adminPasswordRef.name` supplies the initial local administrator password.
  Changing this Credential does not reset a password stored in SQLite.

## First local sign-in

With the default internal access, use [administrative access](../../access.md) to retrieve the initial password
in a private terminal and forward the Service.

```sh
kubectl -n chomage-grafana get secret grafana-security -o jsonpath='{.data.admin-password}' | base64 -d
echo
kubectl -n chomage-grafana port-forward service/grafana 3000:3000
```

Open http://localhost:3000 and sign in as `admin`. Change the password
and store it securely. The Secret retains the initial password.
Local sign-in remains available with SSO enabled.

## Back up and restore

Back up the 5 GiB claim `grafana-data`, the encrypted Credentials and the
means to decrypt them. Uninstalling retains the namespace and claim. The
Package recreates the Secret from the Credentials on reinstall. Restore
the volume and the original Credentials first. Replacing the encryption
key breaks access to saved data source credentials. Changing the storage
class requires a data migration.

## Publish over HTTPS

Add this under `spec.values`, replacing the hostname. A nonempty
`ingress.domain` must be a dedicated lowercase DNS hostname without a
scheme, port, path or wildcard. The default `ingress.edge` is `internet`.
Setting the domain publishes an
[HTTPRoute](../ingress/http-route.md) through the selected [Edge](../edge/README.md).
Wait for DNS and the certificate before using the HTTPS URL.

```yaml
ingress:
  edge: internet
  domain: grafana.example.com
```

## Grant access with Pocket ID

Omit `ingress.domain` or set it to `""` to withdraw the route and the SSO
registration. This can remove the generated OIDC Secret.

Setting a hostname also publishes an [SSO ConfigMap](../sso/oidc-client.md#register-before-installing-sso).
It stays idle until [SSO](../sso/README.md) is installed. Grafana reads
the optional `grafana-oidc` Secret at startup. With missing or incomplete
OIDC credentials, only local sign-in is available. If credentials arrive later
or change, restart Grafana after the client is ready. This briefly interrupts
service. Restart it after withdrawing credentials too.

```sh
kubectl -n chomage-grafana wait --for=condition=Ready oidcclient/grafana --timeout=2m
kubectl -n chomage-grafana rollout restart deployment/grafana
kubectl -n chomage-grafana rollout status deployment/grafana
```

Grant access through an [SSOGroup](../sso/sso-group.md). Choose a new group
name or review existing members before applying this example.

```yaml
apiVersion: sso.chomage.dev/v1
kind: SSOGroup
metadata: {name: grafana-editors, namespace: chomage-system}
spec:
  displayName: Grafana editors
  grants:
    - clientRef: {namespace: chomage-grafana, name: grafana}
      permissions: [write]
```

Add a member in Pocket ID and sign in with SSO in a private window.
Check that the member can edit a dashboard. Grafana selects the highest
granted organization role at login. `admin` grants Admin within the
organization, `write` grants Editor and `read` grants Viewer. Server
administration stays separate. Without a recognized grant, SSO sign-in
fails. Removing a grant does not end existing Grafana sessions.
