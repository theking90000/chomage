# Pinned Talos maintenance API

This client supports the first control-plane installation on one verified Debian guest after a Talos v1.14.8 RAM boot. It has no endpoint discovery, certificate enrollment, provider access, image download or retry loop.

## Trust and access

Use the current fingerprint printed by the [maintenance console](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/pkg/controllers/runtime/maintenance_service_inform.go). Independently verify the guest and the exact fingerprint through the provider console. A fingerprint collected from the same untrusted network connection cannot establish identity.

The input is one canonical padded base64 [SHA-256 digest of the server certificate's SubjectPublicKeyInfo](https://github.com/siderolabs/crypto/blob/v0.6.5/x509/fingerprint.go). Each remote [talosctl command](https://docs.siderolabs.com/talos/v1.14/reference/cli) receives that single digest with `--insecure --cert-fingerprint`, explicit `--nodes` and `--endpoints` set to the same IP, and `--talosconfig /dev/null`. In this mode [the Talos client](https://github.com/siderolabs/talos/blob/v1.14.8/pkg/machinery/client/options.go) dials the node directly and enforces the supplied SPKI digest during TLS verification. The local binary must be trusted and match v1.14.8. Each child has a clean environment and bounded runtime and output.

Talos [runs the maintenance API with the reader role](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/pkg/controllers/runtime/api_service_config.go). The [COSI access policy](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/resources/access.go) allows reads of non-sensitive resource types. Sensitive specifications and direct COSI writes are denied. Talos's [maintenance integration tests](https://github.com/siderolabs/talos/blob/v1.14.8/internal/integration/provision/maintenance_basic.go) exercise LinkStatus access, denied LinkSpec access, and the separate machine configuration RPC.

## Inspection

`Inspect(ctx, config, consoleSPKI)` accepts a validated single-machine `booting` or `installing` checkpoint. It returns zero facts on any failure. A successful result requires all of the following.

- The server reports Linux, the pinned Talos version, the expected architecture and metal mode. The same boot ID and ready maintenance stage must be observed before and after the other reads.
- The hardware UUID, management interface name, active MAC, IP and interface index match the enrollment. The status resources must show a direct maintenance listener and one usable IPv4 default gateway on the same link.
- The [Talos ingress chain](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/pkg/controllers/network/nftables_chain_config.go) has the expected block policy, built-in exceptions and exactly one management rule for TCP 50000 from the enrolled /32. This checks the published Talos resource. External packet filtering and console reachability still require independent verification.
- Volume discovery is ready. The one writable disk matches the exact path and byte count, with a coherent partition table and Linux partition. Additional writable disks, Talos volume markers and a published system disk block installation. Only a successful empty system-disk query counts as absence, together with the positive disk and volume checks.

The COSI reads are separate snapshots. Reserve an exclusive installation window and prevent concurrent configuration changes, reboots or disk replacement. Maintenance inventory cannot attest to the entire underlying hypervisor or establish which operating system owns every partition.

## Destructive operation

The caller obtains explicit installation approval, records a durable `installing` checkpoint and supplies freshly generated machine configuration in memory. `Apply(ctx, config, consoleSPKI, machineConfig)` checks the binding with `talosconfig.VerifySingle` and the selected platform installer digest. It repeats inspection immediately before the single apply attempt. The caller retains responsibility for clearing its input buffer.

**Applying this configuration can destroy all existing data on the selected disk, even with `wipe: false`.** The only write command is [apply-config](https://github.com/siderolabs/talos/blob/v1.14.8/cmd/talosctl/cmd/talos/apply-config.go) with mode auto and configuration on stdin. The [server's acknowledgement](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/internal/server/v1alpha1/v1alpha1_server.go) concerns acceptance of configuration. A nil result gives no proof of completed installation or a subsequent boot.

An `ErrApplyUnconfirmed` result means the installation may already be underway. Never automatically resubmit. Verify the console, checkpoint and authenticated post-boot state independently. Other failures distinguish invalid requests, unavailable tools, missing evidence, mismatched identity, unsafe state and configuration binding failure. Raw CLI diagnostics and private data are never returned.

Tests use synthetic CLI responses and local version/help checks. No guest or external service is contacted.
