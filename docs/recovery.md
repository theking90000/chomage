# Recover an instance

The recovery unit is a trusted instance checkout and one independent master secret. Keep the matching software release available. A private Git host still requires a way to obtain that first checkout. Keep a second copy, for example an offline Git bundle containing the latest verified main. A recovered SSH key cannot fetch its own encrypted archive.

## Create and protect the instance

`chomage init workshop` creates the source checkout. Choose a new age key, a passphrase or a configuration-only draft. Key mode creates a dedicated private file at `$XDG_CONFIG_HOME/chomage/.recovery-keys/workshop.agekey`. The usual base directory is `~/.config`. Preserve the file independently. To use an existing dedicated native age or unencrypted OpenSSH Ed25519 identity, set `CHOMAGE_RECOVERY_IDENTITY` to an absolute file outside Git, owned by you and mode 0600 or 0400.

Passphrase mode reads from a private terminal. For automation, pass one long, unique passphrase through a private file descriptor numbered 3 or higher. Set `CHOMAGE_PASSPHRASE_FD` to its number. Avoid shell history, process arguments, exported secret values and command tracing. No passphrase reset is possible once all copies are lost.

The initializer creates a separate SOPS identity and public policy for `secrets/*.sops.yaml` and JSON. For a GitOps instance it also generates a dedicated read key for Flux. For an optional dashboard writer, use `--dashboard-writer`. Register the public halves with the chosen host. Only public SOPS policy and encrypted recovery data are committed. Provisioning new client profiles or adopting a cluster requires updating the bundle.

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
3. In the instance root, point to the independent key or allow the private passphrase prompt. Run the normal command.

```sh
unset TALOSCONFIG KUBECONFIG
export CHOMAGE_RECOVERY_IDENTITY=/absolute/offline/workshop.agekey
bootstrap
```

For offline verification use `bootstrap recovery check`. To restore client credentials without contacting the cluster use `bootstrap recovery restore`. After restoring, `bootstrap --plan` performs a read-only comparison. Partial, conflicting or insecure profiles are preserved. Set a new, empty private `XDG_CONFIG_HOME` and retry. A missing or expired delivery grant cannot authorize a change. Flux can keep reconciling an already-connected source while the operator is offline.

The live check covers Talos, Kubernetes, etcd health, repository access and the deployed Flux revision. A fresh home test verifies workstation loss. It cannot prove recovery after loss of disks, remote Git access, a provider console, the registry, external data or the entire control plane. Expired clients need a verified reissue from the saved signers. Private signing material stays in the archive during normal startup.

## Rotate safely

Preserve the previous identity and verify an independent replacement before revocation. A changed private key in a profile causes sealing to stop. Changing protection on a new snapshot cannot revoke old copies in Git history. Revoke compromised remote credentials and rotate affected underlying keys. The [archive format and safety tests](../integrations/recovery/README.md) describe what can be stored.
