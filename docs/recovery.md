# Recover an instance

The default is a trusted instance checkout and one master password. On a clean workstation you need the product or its source, GitHub access for the first clone, the required client tools and network connectivity. Neither an SSH agent nor an old workstation profile should be necessary. Keep the matching software release available. A private Git host still requires a way to obtain that first checkout. Keep a second copy, for example an offline Git bundle containing the latest verified main. A recovered SSH key cannot fetch its own encrypted archive.

## Create and protect the instance

`chomage init workshop` creates the source checkout. The interactive default is a passphrase. You can also choose a new age key or a configuration-only draft. Key mode creates a dedicated private file at `$XDG_CONFIG_HOME/chomage/.recovery-keys/workshop.agekey`. The usual base directory is `~/.config`. Preserve the file independently. To use an existing dedicated native age or unencrypted OpenSSH Ed25519 identity, set `CHOMAGE_RECOVERY_IDENTITY` to an absolute file outside Git, owned by you and mode 0600 or 0400.

Passphrase mode reads from a private terminal. For automation, pass one long, unique passphrase through a private file descriptor numbered 3 or higher. Set `CHOMAGE_PASSPHRASE_FD` to its number. Avoid shell history, process arguments, exported secret values and command tracing. No passphrase reset is possible once all copies are lost.

For a protected instance the initializer prints a dedicated Ed25519 public key for Debian. Install that public line using cloud-init or root's authorized_keys when provisioning a new machine. Keep the corresponding private key inside the encrypted archive and the private operational profile. Verify each host key separately using its provider console. The machine key grants no Git rights.

The initializer creates a separate SOPS identity and public policy for `secrets/*.sops.yaml` and JSON. For a GitOps instance it also generates a dedicated read key for Flux and a separate publisher key for bootstrap by default. For an optional dashboard writer, use `--dashboard-writer`. Register the public halves with the chosen host. Only public SOPS policy and encrypted recovery data are committed. Provisioning new client profiles or adopting a cluster requires updating the bundle.

## Convert an existing key-protected instance

Run `bootstrap recovery password` in the trusted checkout while the old key is available. Enter a new passphrase twice in the private terminal. The command decrypts the old snapshot, re-encrypts the same entries, compares the full result in memory and checks the written file again. The old key still unlocks old revisions. A password-protected snapshot is verified without being rewritten if this command is repeated.

For an existing instance missing a dedicated machine key, `bootstrap recovery seal --generate-ssh` creates one and includes it in recovery. A separate `--generate-writer dashboard-writer` can be used at the same time. Neither option registers a key on a server. Verify coverage and commit only the encrypted recovery change.

## Adopt existing credentials

Verify the hardware and public trust anchors first. Both client files must be dedicated to this one cluster, include embedded certificates and be private. Keep shell tracing off. Run from the instance directory.

```sh
export TALOSCONFIG=/absolute/private/path/talosconfig
export KUBECONFIG=/absolute/private/path/kubeconfig
bootstrap recovery seal --mode key --include-platform
bootstrap recovery check
```

With a verified source of the active Talos signing material, supply only the output of the matching `talosctl gen secrets` through a private pipe. Use this alternative when you also need to preserve the ability to issue new clients and machine configurations.

```sh
set -o pipefail
talosctl gen secrets --from-controlplane-config "$verified_control_plane" -o - |
  bootstrap recovery seal --mode key --include-platform --talos-secrets-stdin
```

No machine installation document is stored or applied. The importer validates the CA private key pairs, both public CA fingerprints and the two client profiles. Check the summary. Commit `.gitattributes`, `.sops.yaml` and `recovery/instance.age` to the private instance. Never add the independent key. Sealing unchanged material leaves the Git file intact.

## Start again

1. Obtain a trusted copy of the instance on a clean Linux workstation. Verify its origin and revision. With key encryption, anyone knowing the public recipient can produce a replacement file. Old revisions can also contain valid but revoked credentials.
2. Install the matching `bootstrap`, `talosctl`, `kubectl-1.37`, Git and OpenSSH clients. Check network access to the management endpoints. A changed egress IP can require out-of-band firewall recovery.
3. In the instance root, run the normal command. Enter the password in the private terminal. Only older key-protected instances need `CHOMAGE_RECOVERY_IDENTITY` to point to a key outside the checkout.

```sh
unset TALOSCONFIG KUBECONFIG
unset CHOMAGE_RECOVERY_IDENTITY
bootstrap
```

For offline verification use `bootstrap recovery check`. To restore client credentials without contacting the cluster use `bootstrap recovery restore`. After restoring, `bootstrap --plan` performs a read-only comparison. Partial, conflicting or insecure profiles are preserved. Set a new, empty private `XDG_CONFIG_HOME` and retry. A missing or expired delivery grant cannot authorize a change. Flux can keep reconciling an already-connected source while the operator is offline.

The live check covers Talos, Kubernetes, etcd health, repository access and the deployed Flux revision. A fresh home test verifies workstation loss. It cannot prove recovery after loss of disks, remote Git access, a provider console, the registry, external data or the entire control plane. Private signing material stays in the archive during normal startup.

## If the client certificates have expired

Use `bootstrap recovery reissue /absolute/new-profile-directory` with an absent destination outside Git. The command requires valid pinned CAs, a complete signing export and both original client credentials. It verifies the original clients at their historical validity times before issuing temporary replacements with the same signed subject and groups. Only expired certificates are replaced and the lifetime is at most 24 hours. Point both client environment variables at the new profiles or choose a destination matching the cluster profile path under a new XDG configuration home. Verify access and arrange long-term renewal. This cannot renew an expired CA or repair lost signers.

## Rotate safely

Preserve the previous identity and verify an independent replacement before revocation. A changed private key in a profile causes sealing to stop. Changing protection on a new snapshot cannot revoke old copies in Git history. Revoke compromised remote credentials and rotate affected underlying keys. The [archive format and safety tests](../integrations/recovery/README.md) describe what can be stored.
