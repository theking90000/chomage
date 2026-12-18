# Recover an instance

The default is a trusted instance checkout and one master password. On a clean workstation you need the product or its source, access to the Git host for the first clone, the required client tools and network connectivity. Neither an SSH agent nor an old workstation profile should be necessary. Keep the matching software release available. A private Git host still requires a way to obtain that first checkout. An offline Git bundle is an optional additional safeguard. A recovered SSH key cannot fetch its own encrypted archive.

## Create and protect the instance

`bootstrap init workshop` creates the source checkout. The interactive default is a passphrase. You can also choose a new age key or a configuration-only draft. Key mode creates a dedicated private file at `$XDG_CONFIG_HOME/chomage/.recovery-keys/workshop.agekey`. The usual base directory is `~/.config`. Preserve the file independently. To use an existing dedicated native age or unencrypted OpenSSH Ed25519 identity, set `CHOMAGE_RECOVERY_IDENTITY` to an absolute file outside Git, owned by you and mode 0600 or 0400.

Passphrase mode reads from a private terminal. For automation, pass one long, unique passphrase through a private file descriptor numbered 3 or higher. Set `CHOMAGE_PASSPHRASE_FD` to its number. Avoid shell history, process arguments, exported secret values and command tracing. No passphrase reset is possible once all copies are lost.

Install the `machine` public key printed by init on fresh Debian as `debian` with passwordless sudo or as `root`. Give the dedicated publisher write access to this private instance and the Flux key read access. Provider and Git account recovery stay external.

Protected init generates separate [Key resources](resources/key.md) for SSH, SOPS, the cluster signers and native secrets. Each private credential has its own age ciphertext. One encrypted recovery Key authenticates the instance, its trust pins and each named ciphertext. An ordinary edit can move a whole document without resealing. Keep every Key from the same commit together.

The first enrollment issues platform clients for the chosen endpoint. Each [Tunnel](resources/tunnel.md) machine has its own private key bound to its hardware UUID. The separate operator key provides portable access to the private hub. Bootstrap sends each guest only its own configuration. Flux receives the reader key and approved application grants. Neither a Git reader nor a dashboard pod receives the master password or decrypted recovery index.

## Convert an existing key-protected instance

Run `chomage recovery password` while the old key is available. Enter the new password twice in the private terminal. Conversion authenticates every credential, rewraps the recovery Key and compares the decrypted result before replacing its YAML. Commit and verify from a clean clone. A copy of the old key can still open previous snapshots and their unchanged credentials. Rotate exposed credentials separately.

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

No machine installation document is stored or applied. The importer validates the CA private key pairs, both public CA fingerprints and the two client profiles. Check the summary. Review and commit only the updated YAML containing the Key to the private instance. Never add the independent key. Sealing unchanged material leaves the Git file intact.

## Start again

1. Obtain a trusted copy of the instance on a clean Linux workstation. Verify its origin and revision. With key encryption, anyone knowing the public recipient can produce a replacement file. Old revisions can also contain valid but revoked credentials.
2. Install the matching tools listed in [installation prerequisites](../infrastructure/bootstrap/installation/README.md#starting-conditions). A Tunnel requires outbound UDP to the public endpoint. A standalone host may still restrict access to the original public IP.
3. In the instance root, run the normal command. Enter the password in the private terminal. Only older key-protected instances need `CHOMAGE_RECOVERY_IDENTITY` to point to a key outside the checkout.

```sh
unset TALOSCONFIG KUBECONFIG
unset CHOMAGE_RECOVERY_IDENTITY
bootstrap
```

For offline verification run `chomage recovery check`. To inspect an enrolled platform directly, run the following in the trusted checkout. Substitute the hub's private address from the Tunnel or the standalone management address.

```sh
chomage kubectl get nodes
chomage talosctl --nodes 10.68.0.1 version
```

These wrappers invoke the real clients, including any command that can make changes. They use the selected credential over an inherited memory file, an isolated temporary home and the same operator connection as bootstrap. No profile installation is required. The normal command and `--plan` use a private temporary directory on `/dev/shm`. The process cleans up on normal exit. Protect the host, swap and crash dumps.

Optional `chomage recovery restore` writes an operational profile under `$XDG_CONFIG_HOME/chomage/<name>`. It excludes signers and WireGuard keys. Use the wrappers above for a self-contained private connection. Never commit a restored profile.

The live check covers Talos, Kubernetes, etcd health, repository access and the deployed Flux revision. A fresh home test verifies workstation loss. It cannot prove recovery after loss of disks, remote Git access, a provider console, the registry, external data or the entire control plane. Private signing material stays in the archive during normal startup.

## If the client certificates have expired

Run `bootstrap` as usual. If a client has expired, bootstrap verifies the historical signatures, endpoint pins and original roles and asks for separate approval to issue temporary administrative credentials. Type `renew` followed by the cluster name in the private terminal. Only expired clients change. Temporary credentials last for at most 24 hours and the session removes their private directory on exit. On a fully enrolled platform the encrypted Key stays unchanged, so a later run may ask again. `bootstrap --plan` cannot issue certificates.

For a queued worker or an interrupted installation, bootstrap also verifies the original pair of client identities at a time when both were valid. Before the first Kubernetes binding, review the target and both CA fingerprints. Approval permits use during the session and includes the replacements in the **next separately approved installation checkpoint**. Unlocking alone writes nothing to Git. Stopping before that checkpoint leaves the previous archive intact. The signing authorities, machine identities and pending operation are preserved.

For external tools, use `bootstrap recovery reissue /absolute/new-profile-directory` with an absent destination outside Git. The command requires valid pinned CAs, a complete signing export and both original client credentials. It verifies the original clients at their historical validity times before issuing temporary replacements with the same signed subject and groups. Only expired certificates are replaced and the lifetime is at most 24 hours. Point the external Talos and Kubernetes clients at the two new files. Verify access and arrange long-term renewal. This cannot renew an expired CA or repair lost signers.

## Rotate safely

Preserve the previous identity and verify an independent replacement before revocation. A changed private key in a profile causes sealing to stop. Changing protection on a new snapshot cannot revoke old copies in Git history. Revoke compromised remote credentials and rotate affected underlying keys. The [archive format and safety tests](../integrations/recovery/README.md) describe what can be stored.
