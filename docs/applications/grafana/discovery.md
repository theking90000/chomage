# Publish Grafana dashboards and data sources

Publish labeled ConfigMaps alongside an application. [Grafana](README.md)
discovers existing and new declarations. The application needs no Grafana
credentials or API calls. Keep each dashboard and data source in Git.
Use the UI for resources that people manage manually.

## Choose trusted publishers

Use Kubernetes 1.33 or later for stable native sidecar support.
**Protect the `grafana-discovery` service account in `chomage-grafana`.**
Anyone who can start Pods as that account or request its tokens can
obtain [Grafana server administrator access](#check-synchronization).

**Grafana watches every namespace by default, including on upgrade.**
Treat ConfigMap writers in watched namespaces as Grafana administrators.
They can replace dashboards and configure destinations for requests from
Grafana. Provisioning can expand Grafana environment variables. The sidecar
can also fetch remote files from keys ending in `.url`. Use inline files
only and keep passwords, tokens and credentials out of these ConfigMaps.

To limit discovery to trusted namespaces, set this list under
`Package/grafana` → `spec.values` before publishing.
Create the additional namespaces before installing or upgrading the Package.

```yaml
discoveryNamespaces: [chomage-grafana, chomage-metrics]
```

The list replaces the default `[ALL]`. Use distinct namespace names,
`[ALL]` alone for a fully trusted cluster, or `[]` to disable discovery. The service
account can list and watch **all ConfigMaps** in the selected namespaces,
including unlabeled ones. It gets no Secret permissions. Narrowing the
list can remove provisioned resources.

## Publish a dashboard

This example works without a data source. Publish it in a watched namespace.
Open **Dashboards → Infrastructure → Storage overview**. Allow about 30
seconds for Grafana to scan the files after synchronization. An empty
dashboard with the expected title confirms that discovery works.

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: storage-overview
  namespace: chomage-grafana
  labels:
    grafana.chomage.dev/dashboard: "true"
  annotations:
    grafana.chomage.dev/folder: Infrastructure
data:
  storage.json: |
    {
      "uid": "chomage-storage",
      "title": "Storage overview",
      "tags": ["chomage", "storage"],
      "schemaVersion": 39,
      "panels": []
    }
```

Include the `chomage` tag to list the dashboard on the
[default home page](README.md#customize-the-home-page). The ConfigMap
label controls discovery independently of dashboard tags.

Use one JSON dashboard per `.json` key. The optional folder annotation
selects a relative folder inside the dashboard directory. Omit it for
the top level. Paths outside the directory are rejected. Keep the UID
stable and unique across publishers. Avoid duplicate titles within a folder.

Change the title in Git and verify that the same dashboard updates.
Grafana disallows saving edits to this dashboard in the UI. Removing
the label, file or ConfigMap deletes the provisioned dashboard after sync.

## Publish a data source

[Metrics](../metrics.md#view-metrics-in-grafana) already publishes
**Chomage Prometheus** with UID `chomage-prometheus`. Use that UID in
dashboards for the built-in server. For a separate Prometheus instance,
replace the example URL below with a reachable endpoint. Choose a unique
name and UID within the organization.

**With `prune: true`, removing this data source from provisioning deletes it.**
This includes removing the label, deleting the ConfigMap or excluding its
namespace. Omit `prune` to keep the data source after withdrawal. Check
dependent dashboards before changing the scope.

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: prometheus-source
  namespace: chomage-grafana
  labels:
    grafana.chomage.dev/datasource: "true"
data:
  prometheus.yaml: |
    apiVersion: 1
    prune: true
    datasources:
      - name: Example Prometheus
        uid: example-prometheus
        type: prometheus
        access: proxy
        url: http://prometheus.monitoring.svc:9090
        editable: false
```

Open **Connections → Data sources → Example Prometheus**. In Explore, select it
and run `up` to verify connectivity. Reference the stable UID
`example-prometheus` from dashboards.

Use a separate ConfigMap with `.yaml` or `.yml` keys. Grafana reads its
[native provisioning format](https://grafana.com/docs/grafana/latest/administration/provisioning/).
Filenames include the
namespace and ConfigMap name, so two publishers can use the same file key.
This does not resolve duplicate Grafana identities. Keep all three names
short enough for the resulting filename to fit in 255 bytes.

## Check synchronization

Grafana waits for both sidecars to finish their initial lists, then
starts with the files already present. Dashboard changes use Grafana's
file scanner. If data source files exist at startup, the sidecar reloads
them once Grafana is healthy so Grafana records their pruning settings.
Later changes trigger a local API reload without restarting Grafana. Invalid provisioning files can block startup or reload.

```sh
kubectl -n chomage-grafana logs deployment/grafana -c dashboards
kubectl -n chomage-grafana logs deployment/grafana -c datasources
kubectl -n chomage-grafana logs deployment/grafana -c grafana
```

Check the namespace and exact label value first. For data sources, look for
a successful reload response and inspect Grafana's logs for validation
errors. Correct or withdraw an invalid file in Git. Confirm the sidecar
logged the file write or removal before restarting. If an update was missed,
restart the Deployment to rebuild the files from the current ConfigMaps.

The reload API requires Grafana server administrator rights. Only the data
source sidecar mounts a short-lived token for audience `grafana-reload`.
Grafana verifies it against the Kubernetes API's signing keys and requires
the subject `system:serviceaccount:chomage-grafana:grafana-discovery`.
Grafana can create a server administrator account for this machine identity.
Protect the ability to run Pods as this account or request its tokens.
This works with SSO-only sign-in and needs no local administrator password.
For a 401 response, inspect the Grafana container logs. Grafana must
reach `https://kubernetes.default.svc/openid/v1/jwks` and trust the
cluster CA mounted at `/var/run/kubernetes/ca.crt`. With cluster
impersonation rights, check the service account's access.

```sh
kubectl auth can-i get /openid/v1/jwks --as=system:serviceaccount:chomage-grafana:grafana-discovery --as-group=system:serviceaccounts --as-group=system:authenticated
```
