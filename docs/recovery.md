# Recover an instance

Clone a trusted copy of the private instance and install the [bootstrap prerequisites](../infrastructure/bootstrap/installation/README.md). Access to the Git provider and other external services remains independent.

```sh
cd workshop
chomage recovery check
chomage --plan
chomage
chomage kubectl get nodes
chomage talosctl --nodes 10.68.0.1 version
```

Use the control plane's private IP. Each command accepts the master password from a private terminal, `CHOMAGE_PASSPHRASE` or `CHOMAGE_PASSPHRASE_FD` pointing to an inherited descriptor. Use one method at a time. Never place the password in Git.

The [Key documents](resources/key.md) recover SSH and WireGuard identities and the Talos and Kubernetes signers. Bootstrap issues temporary clients for the declared endpoint. Nothing has to be restored under the workstation's home directory.

Bootstrap seeds `Secret/chomage-operator-age` in the sync namespace. It contains only the operator identity. Protect access to that namespace and its backups. Compromise of this identity also exposes historical ciphertext addressed to it.

Git recovers declared infrastructure and credentials. Application data, provider access, persistent volumes and backups remain separate. Earlier lab formats require a fresh instance. Preserve any previous repository needed to administer existing machines.
