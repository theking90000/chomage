# Initialize a private instance

Run `chomage init workshop` with an empty private Git remote and `talosctl` v1.14.8 available. Enter its Git URL, the verified Ed25519 host key for custom hosts and a unique master password of at least 16 characters. The CLI generates the [Key documents](../../../docs/resources/key.md), shows the exact Git diff and prints SSH registration instructions.

Register the reader and publisher on the remote. Approve once to commit and push `main`. Use `--no-push` to review and commit locally, then `chomage init --resume` in the checkout after registration. The latter also handles a failed first push. See [first installation](../installation/README.md).
