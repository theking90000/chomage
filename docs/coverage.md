# Reference infrastructure coverage

Static review of `server-setup` at commit `8d14991`. No modules were evaluated and no deployment scripts ran. A module being present does not establish that it is enabled in production. No private inventory was needed.

| Reference source | Behavior and dependencies | Target or disposition |
|---|---|---|
| `scripts/`, `template/` | Conversion, hardware adoption, key generation, validation, Colmena deployment | One reconciliation loop. Retire the NixOS scripts |
| `modules/nodes`, `lib/services` | Registered tags, local activation, global host and IP discovery | Roles, explicit placement, Services and cluster DNS |
| `network/network`, SSH, WireGuard | DHCP, IPv6, encrypted mesh, administrative access | Establish Talos networking before Kubernetes. Limit SSH to initial access |
| `security/acls` | Resolve tags to IPs, allow lists, default drop and local exceptions | Host filtering and NetworkPolicy with enforcement to verify |
| `web/ingress`, Nginx, VTS | HTTPS, host and path prefixes, duplicate guards, multiple backends, exceptions, private metrics | Derived Gateway routes, verify upstream TLS |
| `security/acme`, `lib/acme` | Group claims, select issuers, renewal and service reload | Staging cert-manager and DNS scoped to a delegated subdomain |
| `security/sso`, Kanidm, oauth2-proxy | Directory, groups, LDAPS, OIDC clients, proxy for legacy apps, rotation | Prove identity and group migration |
| Rauthy | Independent provider, Hiqlite backup and proxy trust | Evaluate separately and preserve distinct identities |
| `lib/ops`, SOPS | Recipients and least-privilege files outside the store, systemd credentials | SOPS/age, separate Flux keys and infrastructure recovery |
| `monitoring/` | Exporters, global targets, Prometheus, Grafana dashboards and SSO roles | Discovery, metrics and dashboards need capacity and testing |
| `backup/` | Combined paths and preparation hooks, Restic, metrics, retention for seven days, four weeks and six months | Application-specific consistency and restore checks. Defer pruning |
| `network/rclone-sync` | Targeted mounts, VFS caching, renewable OAuth tokens, crypt and boot dependencies | Separate object storage, volumes and backup data. Defer FUSE |
| Docker Registry | Publication, reads, storage, ACLs and telemetry | Configurable external dependency. Defer self-hosting |
| Gitea, Reposilite | Repositories and artifacts, access, metrics, data and Gitea OIDC | Defer content and client migration |
| Filesave, www, ntfy | Files, static websites, notifications, ACLs, routes, state and metrics | Qualify storage and deployment per service |
| Synapse | Federation, well-known routes, identity, signing, media, PostgreSQL dump with C collation | Prove coordinated recovery before migration |
| Rust Storage Streamer | File and S3 gateways, external data, two SQLite catalogs and exporter metrics | Preserve catalogs and remote data separately. Verify S3 independence |
| SNCB Insights | Scheduled collection, application and data | Defer scheduling and packaging |
| Jellyfin | Previously manual settings and library, Jellarr metrics, restricted port, private metrics route, state backup, daily restart | Independent application qualification is deferred while infrastructure tooling is under development |
| Sonarr, Radarr | Catalogs, consistent SQLite backups, shared paths and monitoring | Verify paths, permissions and snapshots |
| qBittorrent, Deluge, separate variants, Transmission, Prowlarr and JOAL | Shared network namespace and third-party VPN, egress guard, co-location constraints, independent state | Deferred. No unencrypted fallback or real traffic in tests |
| `virtualisation/debian-vm` | Host-managed VM and networking | Outside the platform. No VM creation |

Paths are relative to `nixos/modules` or `nixos/lib` where abbreviated. Cross-host contributions determine routes, identity clients, dashboards and scrape targets. Compile the whole dependency graph before selecting local resources. Removing a service must never imply deleting its volumes or revoking an identity.
