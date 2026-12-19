# Initialize a private instance

Run `chomage init workshop` with an empty private Git remote and `talosctl` v1.14.8 available. Enter its Git URL, the verified Ed25519 host key for custom hosts and a unique master password of at least 16 characters. The CLI generates the [Key documents](../../../docs/resources/key.md), shows the exact Git diff and prints SSH registration instructions.

For a `github.com` remote with `gh` installed, approve the Git diff and choose whether to register the three deploy keys automatically. This requires permission to manage deploy keys on the empty private repository. Chomage grants read access to `git-reader` and write access to both `git-bootstrap` and `git-writer`. Decline to register keys manually, for example to leave the cluster writer disabled. The initial push needs the reader and bootstrap publisher.

`--no-push` keeps setup local. Run `chomage init --resume` in the checkout to finish publication. A retry reuses matching deploy keys. It never removes keys or changes their permissions. If registration stops midway, keys already added remain registered.

Init appends [Application/chomage](../../../docs/resources/application.md#reserved-application) after the Cluster in `cluster.yaml` using `---`. The two documents can be moved independently. The initial [Registry](../../../docs/gitops.md#registry) uses anonymous GHCR pulls. No registry login is requested during initialization. See [first installation](../installation/README.md).
