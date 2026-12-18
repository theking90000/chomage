# Recover an instance

The default is a trusted instance checkout and one master password. On a clean workstation you need the product or its source, access to the Git host for the first clone, the required client tools and network connectivity. Neither an SSH agent nor an old workstation profile should be necessary. Keep the matching software release available. A private Git host still requires a way to obtain that first checkout. An offline Git bundle is an optional additional safeguard. A recovered SSH key cannot fetch its own encrypted archive.

## Create and protect the instance

`bootstrap init workshop` creates the source checkout. The interactive default is a passphrase. You can also choose a new age key or a configuration-only draft. Key mode creates a dedicated private file at `$XDG_CONFIG_HOME/chomage/.recovery-keys/workshop.agekey`. The usual base directory is `~/.config`. Preserve the file independently. To use an existing dedicated native age or unencrypted OpenSSH Ed25519 identity, set `CHOMAGE_RECOVERY_IDENTITY` to an absolute file outside Git, owned by you and mode 0600 or 0400.

Passphrase mode reads from a private terminal. For automation, pass one long, unique passphrase through a private file descriptor numbered 3 or higher. Set `CHOMAGE_PASSPHRASE_FD` to its number. Avoid shell history, process arguments, exported secret values and command tracing. No passphrase reset is possible once all copies are lost.

For a protected instance the initializer prints a dedicated Ed25519 public key for Debian. Install that public line using cloud-init or root's authorized_keys when provisioning a new machine. The matching private key stays inside the password-protected Keyring. The installing command uses it in memory. Verify each host key separately using its provider console. The machine key grants no Git rights.

The `Keyring` resource contains `spec.publicKeys`, `spec.sopsRecipient` and `spec.encrypted`. Its filename and position are arbitrary. A dedicated SOPS identity is reserved for workload secret management. The initial workflow does not yet provision decryption for workloads. The initializer also generates a read key for Flux and a separate publisher key for bootstrap. Use `--dashboard-writer` for a further independent writer. Register each public key with its intended destination.

A new instance starts without platform credentials. During first installation the command generates the Talos trust material, Kubernetes CA, dedicated client profiles and associated signers. Each encrypted checkpoint is bound to the exact enrolled machine and stage. After readiness the cluster UID and the two public CA fingerprints bind access. `bootstrap recovery check` reports coverage. On a completed new installation expect both platform profiles and cluster signers to be present.

If the instance uses a [Tunnel](resources/tunnel.md), the same encrypted archive holds the WireGuard private keys by hardware UUID. The public Tunnel keeps the assigned addresses and public keys. Bootstrap verifies both halves on every unlock and binds the network to the checkpoint. An ordinary client restore leaves the WireGuard keys and cluster signers in the encrypted archive. Preserve the whole matching Git revision.

## Convert an existing key-protected instance

Run `bootstrap recovery password` in the trusted checkout while the old key is available. Enter a new passphrase twice in the private terminal. The command decrypts the old snapshot, re-encrypts the same entries, compares the full result in memory and checks the written file again. The old key still unlocks old revisions. A password-protected snapshot is verified without being rewritten if this command is repeated.

For an existing instance missing a dedicated machine key, `bootstrap recovery seal --generate-ssh` creates one and includes it in recovery. A separate `--generate-writer dashboard-writer` can be used at the same time. Neither option registers a key on a server. Verify coverage and commit only the encrypted recovery change.

## Adopt existing credentials

Verify the hardware and public trust anchors first. Both client files must be dedicated to this one cluster, include embedded certificates and be private. Keep shell tracing off. Run from the instance directory.

```sh
export TALOSCONFIG=/absolute/private/path/talosconfig
export KUBECONFIG=/absolute/private/path/kubeconfig
bootstrap recovery seal --include-platform
bootstrap recovery check
```

With a verified source of the active Talos signing material, supply only the output of the matching `talosctl gen secrets` through a private pipe. Use this form when you also need to preserve the ability to issue new clients and machine configurations.

```sh
set -o pipefail
talosctl gen secrets --from-controlplane-config "$verified_control_plane" -o - |
  bootstrap recovery seal --include-platform --talos-secrets-stdin
```

No machine installation document is stored or applied. The importer validates the CA private key pairs, both public CA fingerprints and the two client profiles. Check the summary. Review and commit only the updated YAML containing the Keyring to the private instance. Never add the independent key. Sealing unchanged material leaves the Git file intact.

## Start again

1. Obtain a trusted copy of the instance on a clean Linux workstation. Verify its origin and revision. With key encryption, anyone knowing the public recipient can produce a replacement file. Old revisions can also contain valid but revoked credentials.
2. Install the matching `bootstrap`, `talosctl`, `kubectl-1.37`, Git and OpenSSH clients. Check network access to the management endpoints. A changed egress IP can require out-of-band firewall recovery.
3. In the instance root, run the normal command. Enter the password in the private terminal. Only older key-protected instances need `CHOMAGE_RECOVERY_IDENTITY` to point to a key outside the checkout.

```sh
unset TALOSCONFIG KUBECONFIG
unset CHOMAGE_RECOVERY_IDENTITY
bootstrap
```

For offline verification use `bootstrap recovery check`. The usual `bootstrap` and `bootstrap --plan` flows recover an ephemeral client directory under `/dev/shm`. They remove it on normal return. A hard kill can leave a private directory on tmpfs until cleanup or reboot. Existing local credentials cannot substitute for the Keyring. Administrative signing material stays in memory. A successful unlock grants no standing permission to change infrastructure.

For explicit use with other clients, `bootstrap recovery restore` writes a private operational profile to `$XDG_CONFIG_HOME/chomage/<name>` (usually under `~/.config`). This optional export includes operational Git and machine keys. Protect it as sensitive. The export excludes the signing archive. Partial, conflicting or insecure profiles are preserved. Choose a fresh private destination via `XDG_CONFIG_HOME` if needed. Flux can keep reconciling a connected source while the operator is offline.

The live check covers Talos, Kubernetes, etcd health, repository access and the deployed Flux revision. A fresh home test verifies workstation loss. It cannot prove recovery after loss of disks, remote Git access, a provider console, the registry, external data or the entire control plane. Private signing material stays in the archive during normal startup.

## If the client certificates have expired

Run `bootstrap` as usual. If a client has expired, bootstrap verifies the historical signatures, endpoint pins and original roles and asks for separate approval to issue temporary administrative credentials. Type `renew` followed by the cluster name in the private terminal. Only expired clients change. Temporary credentials last for at most 24 hours and the session removes their private directory on exit. On a fully enrolled platform the encrypted Keyring stays unchanged, so a later run may ask again. `bootstrap --plan` cannot issue certificates.

For a queued worker or an interrupted installation, bootstrap also verifies the original pair of client identities at a time when both were valid. Before the first Kubernetes binding, review the target and both CA fingerprints. Approval permits use during the session and includes the replacements in the **next separately approved installation checkpoint**. Unlocking alone writes nothing to Git. Stopping before that checkpoint leaves the previous archive intact. The signing authorities, machine identities and pending operation are preserved.

For external tools, use `bootstrap recovery reissue /absolute/new-profile-directory` with an absent destination outside Git. The command requires valid pinned CAs, a complete signing export and both original client credentials. It verifies the original clients at their historical validity times before issuing temporary replacements with the same signed subject and groups. Only expired certificates are replaced and the lifetime is at most 24 hours. Point the external Talos and Kubernetes clients at the two new files. Verify access and arrange long-term renewal. This cannot renew an expired CA or repair lost signers.

## Rotate safely

Preserve the previous identity and verify an independent replacement before revocation. A changed private key in a profile causes sealing to stop. Changing protection on a new snapshot cannot revoke old copies in Git history. Revoke compromised remote credentials and rotate affected underlying keys. The [archive format and safety tests](../integrations/recovery/README.md) describe what can be stored.
