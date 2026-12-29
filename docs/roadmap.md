# Roadmap

The milestones below show the proposed build
order. Independent work can move ahead in parallel.

## 1. Update an application from Git

- [x] **[Git Editor](applications/git-editor.md)** — Review and publish changes to a GitSync branch using a separate writer Credential.
- [x] **[Auto Updater](applications/auto-updater.md)** — Track OCI chart tags or SemVer ranges and commit selected digests through Git Editor.

## 2. Make the application reachable

- [x] **[Edge topology](applications/edge/README.md)** — Track selected addresses on Kubernetes nodes independently of ingress.
- [x] **[DNS](applications/dns/README.md)** — Manage records through ExternalDNS. Optionally publish A and AAAA records that follow Edge addresses.
- [x] **[ACME certificates](applications/certs/README.md)** — Issue and renew certificates using DNS-01 through DNSBinding.
- [ ] **Ingress** — Route traffic from Edge to the application, with optional DNS and HTTPS. Start with HTTP, then decide which other protocols and TLS modes to support.
- [ ] **Git webhooks** — Once a receiver is reachable, use Flux to trigger sync on push.

## 3. Run applications that need persistent data

- [ ] **Volume backups** — Support persistent volume backups and restores. Evaluate restic first.
- [ ] **Storage** — Offer local, portable and remote storage with integrated volume backups. Define when to retain or delete volumes after application removal.

## 4. See and manage the installation

- [ ] **Monitoring and alerts** — Surface stalled syncs, failed updates, expiring certificates and overdue backups across the installation.
- [ ] **Metrics dashboards** — Show health and trends over time, potentially in Grafana.
- [ ] **User identities and SSO** — Let operators sign in and manage frontend accounts.
- [ ] **Management dashboard** — Bring status and metrics together, then let authorized users review and push changes through Git Editor.

## Ongoing and later work

**Ongoing — Application integrations** — Add support for applications as the capabilities they need become available.

### Much later

- [ ] **Always Auth** — Enforce access to cluster components.
- [ ] **Credential rotation and revocation** — Integrate with supported providers to issue replacement credentials and revoke credentials at the source.
