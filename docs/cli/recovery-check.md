# Check your recovery credentials

From the root of your private repository, run this command and enter your master password.

```sh
chomage recovery check
```

Chomage unlocks and verifies the encrypted [Keys](../resources/key.md) offline. It also displays the public keys you can register with your Git host or install on a Debian machine.

On a replacement workstation, a trusted checkout and your master password are enough to [recover your credentials](../recovery.md). Run [`chomage --plan`](plan.md) to check connectivity and the current state of your infrastructure.

Keep separate backups of your application data and an independent way to access your Git host and infrastructure providers.
