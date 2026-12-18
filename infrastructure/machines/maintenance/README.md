# Pinned Talos maintenance API

This client checks one verified Debian guest after a Talos v1.14.8 RAM boot. It supports initial control-plane installation and one checkpointed worker joining an existing Tunnel cluster. It has no endpoint discovery, certificate enrollment, provider access, image download or retry loop.

## Trust and access

Use the current fingerprint printed by the [maintenance console](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/pkg/controllers/runtime/maintenance_service_inform.go). Independently verify the guest and the exact fingerprint through the provider console. A fingerprint collected from the same untrusted network connection cannot establish identity.

The input is one canonical padded base64 [SHA-256 digest of the server certificate's SubjectPublicKeyInfo](https://github.com/siderolabs/crypto/blob/v0.6.5/x509/fingerprint.go). Each remote [talosctl command](https://docs.siderolabs.com/talos/v1.14/reference/cli) receives that single digest with `--insecure --cert-fingerprint`, explicit `--nodes` and `--endpoints` set to the same IP, and `--talosconfig /dev/null`. In this mode [the Talos client](https://github.com/siderolabs/talos/blob/v1.14.8/pkg/machinery/client/options.go) dials the node directly and enforces the supplied SPKI digest during TLS verification. The local binary must be trusted and match v1.14.8. Each child has a clean environment and bounded runtime and output.

Talos [runs the maintenance API with the reader role](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/pkg/controllers/runtime/api_service_config.go). The [COSI access policy](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/resources/access.go) allows reads of non-sensitive resource types. Sensitive specifications and direct COSI writes are denied. Talos's [maintenance integration tests](https://github.com/siderolabs/talos/blob/v1.14.8/internal/integration/provision/maintenance_basic.go) exercise LinkStatus access, denied LinkSpec access, and the separate machine configuration RPC.

## Inspection

`Inspect(ctx, config, consoleSPKI)` requires a validated `booting` or `installing` checkpoint. The caller authenticates the complete inventory and checkpoint with the encrypted Keyring first. A worker join retains the cluster's system UID, identifies that worker in `trust.joining` and requires both hub and worker Tunnel assignments. The initial control plane requires an unbound cluster with a single enrolled machine. Either case can include waiting workers without assignments.

The client uses `Config.InstallTarget()` and pins every command to that machine's management address and console fingerprint. Waiting declarations, the hub UDP endpoint and private tunnel addresses cannot redirect it. Inspection returns zero facts on any failure. A successful result requires all of the following.

- The server reports Linux, the pinned Talos version, the expected architecture and metal mode. The same boot ID and ready maintenance stage must be observed before and after the other reads.
- The hardware UUID, management interface name, active MAC, IP and interface index match the enrollment. The status resources must show a direct maintenance listener and one usable IPv4 default gateway on the same link.
- Tunnel installations require a physical [link MTU](https://github.com/siderolabs/talos/blob/v1.14.8/pkg/machinery/resources/network/link_status.go) of at least 1480 bytes for a 1420-byte WireGuard packet over IPv4. This check covers the local uplink. The operator must also check path MTU across providers.
- For a Tunnel, all observed IPv4 address ranges and main-table route destinations must stay clear of the tunnel, pod and service networks. The [route status](https://github.com/siderolabs/talos/blob/v1.14.8/pkg/machinery/resources/network/route_status.go) checks include DHCP routes, preferred sources, gateways and individual next-hop gateways. A default destination (empty or `0.0.0.0/0`) is allowed. Its gateway and explicit source still undergo the same checks. A /32 lease may have an off-subnet gateway. IPv6 routes and non-main routing tables are outside this IPv4 check.
- The [Talos ingress chain](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/pkg/controllers/network/nftables_chain_config.go) has the expected block policy, built-in exceptions and exactly one management rule for TCP 50000 from the enrolled /32. This checks the published Talos resource. External packet filtering and console reachability still require independent verification.
- Volume discovery is ready. The one writable disk matches the exact path and byte count, with a coherent partition table and Linux partition. Additional writable disks, Talos volume markers and a published system disk block installation. Only a successful empty system-disk query counts as absence, together with the positive disk and volume checks.

The COSI reads are separate snapshots. Reserve an exclusive installation window and prevent concurrent configuration changes, reboots or disk replacement. Maintenance inventory cannot attest to the entire underlying hypervisor or establish which operating system owns every partition.

## Destructive operation

The caller obtains explicit installation approval, records a durable `installing` checkpoint and supplies freshly generated machine configuration in memory. `Apply(ctx, config, consoleSPKI, machineConfig, approval)` checks the selected platform installer digest and calls `talosconfig.VerifySingle` for the first control plane or `talosconfig.VerifyWorker` for the joining worker. The public inventory cannot authenticate secret join tokens. Generate each payload from the authenticated cluster export and clear the caller's input buffer after use.

Set `Approval.Facts` to the exact in-memory result of the inspection reviewed by the operator. This value includes the console key binding. A serialized report cannot restore approval. The client repeats the full inspection, compares every fact, then calls `Approval.Verify(ctx)` once immediately before sending the request. The caller must implement a one-use check of the approved reservation and return only errors safe to display. A missing verifier, changed facts, failed check or cancellation stops dispatch. The caller owns the freshness of the approval and must prevent concurrent changes through the handoff.

**Applying this configuration can destroy all existing data on the selected disk, even with `wipe: false`.** The only write command is [apply-config](https://github.com/siderolabs/talos/blob/v1.14.8/cmd/talosctl/cmd/talos/apply-config.go) with mode auto and configuration on stdin. The [server's acknowledgement](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/internal/server/v1alpha1/v1alpha1_server.go) concerns acceptance of configuration. A nil result gives no proof of completed installation or a subsequent boot.

An `ErrApplyUnconfirmed` result means the installation may already be underway. Never automatically resubmit. Verify the console, checkpoint and authenticated post-boot state independently. Other failures distinguish invalid requests, unavailable tools, missing evidence, mismatched identity, unsafe state and configuration binding failure. Raw CLI diagnostics and private data are never returned.

Tests use synthetic CLI responses, local version/help checks and offline native configuration generation with ephemeral test material. No guest or external service is contacted.
