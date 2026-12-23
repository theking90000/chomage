# Recover access on a new workstation

Clone a trusted copy of your private repository and [install the CLI](README.md#getting-started). From the root of the checkout, run the following command and enter your master password.

```sh
chomage recovery check
```

Chomage unlocks and verifies the encrypted [Keys](../resources/core/key.md) offline. It also displays the public keys you can register with your Git host or install on a Debian machine.

For each [opaque Key](../resources/core/key.md#opaque-credentials), the check verifies the master-only recipient, the encrypted name and instance binding, and the payload size. It never prints the bytes or contacts the provider. Check separately whether the provider still accepts the credential.

The CLI prepares temporary credentials for each command. You can now [inspect the cluster](kubectl.md) or [connect to a machine](talosctl.md). Run [`chomage --plan`](plan.md) to check what needs attention. You can recover access without applying any changes.

## If you can’t connect

Check the WireGuard endpoints, UDP forwarding and recovery peer configuration. With several reachable control planes, a new command can connect through another one. If a connection failed during a write, check the target before retrying. The write may have succeeded.

Keep separate backups of your application data and an independent way to access your Git host and infrastructure providers. If a machine has failed permanently, see [Replace a failed control plane](replace-control-plane.md).

## Supply the password without a prompt

Use `CHOMAGE_PASSPHRASE_FD` to identify an inherited file descriptor containing the password, or set `CHOMAGE_PASSPHRASE` in a private environment. Use only one method. Keep the password out of command arguments, logs and Git.
