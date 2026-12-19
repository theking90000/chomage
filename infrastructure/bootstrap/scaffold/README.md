# Initialize a private instance

Run `chomage init workshop` with an empty private Git remote and `talosctl` v1.14.8 available. Enter its Git URL, the verified Ed25519 host key for custom hosts and a unique master password of at least 16 characters. The CLI generates the [Key documents](../../../docs/resources/key.md), shows the exact Git diff and prints SSH registration instructions.

Grant `git-reader` read access and `git-bootstrap` write access on the remote. Register `git-writer` with write access for in-cluster editors only. The initial [Registry](../../../docs/gitops.md#registry) uses anonymous GHCR pulls. No registry login is requested during initialization. Approve once to commit and push `main`. Use `--no-push` to review and commit locally, then `chomage init --resume` in the checkout after registration. The latter also handles a failed first push. See [first installation](../installation/README.md).
