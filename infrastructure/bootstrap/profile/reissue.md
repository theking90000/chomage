# Temporary operator clients

For an already bound cluster, `bootstrap` verifies the encrypted archive once and can ask for temporary renewal before observation. The session keeps the original signers in memory and projects operational files into a private directory on tmpfs. The prompt shows the affected clients and the earliest expiry of the resulting pair. An offline plan, a missing terminal or a refusal cannot mint a certificate.

An interrupted installation can also resume with expired clients. The original
pair must have been valid together, with the enrolled endpoints and exact
installation identities. Approved replacements remain in memory until the
next separately authorized checkpoint seals them in the Keyring.

## Explicit offline export

`profile.Reissue(ctx context.Context, root, destination string) (profile.Reissued, error)`
reads an existing instance checkout. Use a trusted revision and either the
independently held recovery key or the master passphrase. The signing export
and both original client credentials must already be in the authenticated
archive. Keep the system clock accurate.

Supply a new absolute destination outside the checkout. The final directory
must be absent. A successful call atomically installs a private 0700 profile
with 0600 files. The profile includes the Talos and Kubernetes clients and
the original operational credentials, including any Git writer keys. It
excludes the cluster signing export and internal authority metadata. Protect
the destination independently of the temporary client lifetime.

The result's `Talos` and `Kubernetes` fields identify replaced clients.
`Expires` is the earlier of the two resulting client expiry times. The
function leaves the archive, active environment and existing profiles alone.
The caller can explicitly use the new `talosconfig` and `kubeconfig` paths.

For Tunnels with an enrolled operator, both profiles keep the hub's private
WireGuard address. An offline export contains no WireGuard keys and does
not establish a route to that address. Use the authenticated Tunnel to
reach it. Older Tunnels without an operator keep the original physical
endpoint. Renewal never switches between the two.

## Verification and limits

- Ordinary restore and activation still require current clients. Offline
  reissue requires at least one expired client. An unexpired peer is copied
  unchanged.
- The current signing authorities must match the pinned public CAs. Both
  original private keys, signed clients, contexts, endpoints and trust chains
  are checked before signing. Each expired client is verified inside its
  original validity window with the corresponding CA.
- Only directly signed client-authentication leaves with digital-signature
  usage and optional key encipherment are supported. Talos needs at least
  one `os:` organization. Kubernetes needs a common name. Extra identities,
  server or signing usage, intermediates, unrecognized extensions and
  ambiguous YAML fail closed.
- Each replacement has a fresh Ed25519 key and serial number. The signed
  subject is copied byte for byte, preserving the original groups. New
  certificates allow digital signatures for client authentication only.
  Lifetime is capped at 24 hours, the original lifetime and the remaining
  CA validity.
- Offline verification cannot detect a later revocation, a superseded
  checkout, a replaced live trust root or changed server-side authorization.
  Verify provenance and use the explicit operation only when the original
  identity is still authorized. Reissue does not rotate CAs or renew the
  archived snapshot.

Synthetic verification includes both expiry orders, non-overlapping original
windows, full-cost password recovery, issuer expiry, role preservation,
tampering and key isolation.

```sh
go test -count=1 -run 'Test(Reissue|TalosIssuerKeyLabels|RecoveryNever)' ./infrastructure/bootstrap/profile
```
