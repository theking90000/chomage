# Grafana

Build dashboards in Grafana and keep them on a persistent volume. This
Package runs one Grafana instance per cluster with SQLite. Add data sources
and dashboards in the UI. [Metrics](../metrics.md) is optional.

## Install

Declare the Package in Git using the [Repository and digest instructions](../README.md#declare-a-package-in-yaml).
Replace the digest and choose a filesystem [StorageClass](../storage/README.md)
that supports ReadWriteOnce.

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
```

With only the required `storageClassName`, Grafana stays inside the cluster.
Use [administrative access](../../access.md) to retrieve the initial password
in a private terminal and forward the Service.

```sh
kubectl -n chomage-grafana get secret grafana-security -o jsonpath='{.data.admin-password}' | base64 -d
echo
kubectl -n chomage-grafana port-forward service/grafana 3000:3000
```

Open http://localhost:3000 and sign in as `admin`. Change the password
and store it securely. The Secret holds only the initial password.
Local sign-in remains available with SSO enabled.

**Back up both the 5 GiB claim `grafana-data` and the Secret `grafana-security`.**
Grafana needs the original key to decrypt stored data source credentials.
Uninstalling retains the namespace, claim and Secret. Restore them together
before reinstalling. Changing the storage class requires a data migration.

## Publish over HTTPS

Add this under `spec.values`, replacing the hostname. By default
`ingress.enabled` is false and `ingress.edge` is `internet`.
Enabling it requires a dedicated `ingress.domain` and publishes an
[HTTPRoute](../ingress/http-route.md) through the selected [Edge](../edge/README.md).
Wait for DNS and the certificate before using the HTTPS URL.

```yaml
ingress:
  enabled: true
  edge: internet
  domain: grafana.example.com
```

## Grant access with Pocket ID

Enabling ingress also publishes an [SSO ConfigMap](../sso/oidc-client.md#register-before-installing-sso).
It stays idle until [SSO](../sso/README.md) is installed. Grafana reads
the optional `grafana-oidc` Secret at startup. If credentials arrive later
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
