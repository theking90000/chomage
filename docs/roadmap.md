# Roadmap

**Next up — Git Editor.** The milestones below show the proposed build
order. Independent work can move ahead in parallel.

## 1. Update an application from Git

- [ ] **Git Editor** — Extend the [existing editor](../packages/git/editor) to apply, commit and push reviewed changes to the target branch. Keep GitSync credentials read-only.
- [ ] **Credential rotation and revocation** — Integrate with supported providers to issue replacement credentials and revoke credentials at the source.
- [ ] **Auto Updater** — Use Flux to track a version, a semantic version range or a moving tag. Write the selected image digest to Git and let GitSync pick it up.

## 2. Make the application reachable

- [ ] **Edge topology** — Choose the machines and addresses where traffic enters. Adapt the [earlier Edge design](https://github.com/theking90000/chomage/blob/f8ecd2704a35f497ba2ff8f2eb282b6c8c30b297/.github/application-design/edge.md) so Edge works without ingress.
- [ ] **DNS** — Manage records through ExternalDNS. Optionally publish A and AAAA records that follow Edge addresses.
- [ ] **ACME certificates** — Automate issuance and renewal. Explore using the DNS integration for DNS-01 challenges.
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

**Much later**, introduce Always Auth to enforce access to cluster components.
