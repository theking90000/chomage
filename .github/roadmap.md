# Roadmap

The milestones below show the proposed build
order. Independent work can move ahead in parallel.

## 1. Update an application from Git

- [x] **[Git Editor](../docs/applications/git-editor.md)** — Review and publish changes to a GitSync branch using a separate writer Credential.
- [x] **[Auto Updater](../docs/applications/auto-updater.md)** — Track OCI chart tags or SemVer ranges and commit selected digests through Git Editor.

## 2. Make the application reachable

- [x] **[Edge topology](../docs/applications/edge/README.md)** — Track selected addresses on Kubernetes nodes independently of ingress.
- [x] **[DNS](../docs/applications/dns/README.md)** — Manage records through ExternalDNS. Optionally publish A and AAAA records that follow Edge addresses.
- [x] **[ACME certificates](../docs/applications/certs/README.md)** — Issue and renew certificates using DNS-01 through DNSBinding.
- [x] **[Ingress](../docs/applications/ingress/README.md)** — Route HTTP and HTTPS from Edge addresses to Services with HTTPRoutes.
- [x] **[GitWatch](../docs/applications/git-watch/README.md)** — Optionally trigger Flux on authenticated GitHub or GitLab pushes through Ingress.

## 3. Run applications that need persistent data

- [x] **[Backup](../docs/applications/backup/README.md)** — Save Restic snapshots of filesystem claims and restore them into empty claims.
- [x] **[Backup Scheduler](../docs/applications/backup-scheduler/README.md)** — Schedule PVC backups and track recent results.
- [x] **[Local Storage](../docs/applications/storage/README.md)** — Provision volumes on a specific machine from a storage pool.
- [x] **[Portable Storage](../docs/applications/portable-storage/README.md)** — Recover a volume on another eligible machine from a verified Restic snapshot.
- [x] **[Remote Storage](../docs/applications/remote-storage/README.md)** — Mount shared or per-claim directories through rclone.

All three storage classes use the `Retain` reclaim policy to preserve volumes after claim deletion.

## 4. See and manage the installation

- [x] **[Metrics Server](../docs/applications/metrics-server.md)** — Provide pod and node CPU and memory measurements for autoscaling.
- [x] **[Metrics](../docs/applications/metrics.md)** — Collect and query historical metrics from kubelets and annotated pods with standalone Prometheus.
- [ ] **Monitoring and alerts** — Surface stalled syncs, failed updates, expiring certificates and overdue backups across the installation.
- [ ] **Metrics dashboards** — Show health and trends over time, potentially in Grafana.
- [ ] **User identities and SSO** — Let operators sign in and manage frontend accounts.
- [ ] **Management dashboard** — Bring status and metrics together, then let authorized users review and push changes through Git Editor.

## Ongoing and later work

**Ongoing — Application integrations** — Add support for applications as the capabilities they need become available.

- [ ] **[Prometheus query authentication](../docs/applications/metrics.md#access-and-prerequisites)** — Deferred for an estimated 2–3 months as of January 2027. Grafana sign-in does not protect direct queries.

### Much later

- [ ] **Always Auth** — Enforce access to cluster components.
- [ ] **Credential rotation and revocation** — Integrate with supported providers to issue replacement credentials and revoke credentials at the source.
