# Credentials and recovery

A [Credential](resources/credentials.chomage.dev/credential.md) contains an encrypted value. An [Identity](resources/credentials.chomage.dev/identity.md) contains a key that can decrypt values addressed to it. Configuration refers to a credential by name, so a DNS token can change without rewriting every record.

## Choose who can decrypt a value

`chomage init` creates a personal identity protected by your passphrase and a separate key for the cluster. The cluster can decrypt shared SSH and WireGuard keys, including the workstation key, the cluster secret and trust token. The certificate authority credentials stay personal.

Use `chomage credential add` for a file up to 128 KiB. Keep the original file outside Git. Share it with the operator only if an application needs it while your computer is offline. `chomage identity create` creates an additional passphrase-protected identity. Existing credentials keep their original recipients.

Treat anyone who can publish workloads or request shared credentials as trusted. Revoking a provider token at its source cuts off access even if a copy remains in a Secret or Git history.

## Preserve recovery material

Keep independent copies of the private repository, identity passphrases, Git access and provider recovery information. Where you use [Backup](applications/backup/README.md), preserve repository credentials, the verified repository ID and snapshot identifiers outside the cluster. Git stores configuration. Volume contents require separate backups.

If you lose your workstation, recover a trusted checkout and [export fresh access configurations](access.md). If a machine stops during installation, review [installation recovery](resources/talos.chomage.dev/talos-enrollment.md#grub-installation-and-restart) before retrying. For lost application data, [restore into an empty claim](applications/backup/README.md#restore-into-an-empty-claim).
