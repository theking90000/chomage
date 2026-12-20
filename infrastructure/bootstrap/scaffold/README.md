# Initialize a private instance

Run `chomage init workshop` with an empty private Git remote. Enter its Git URL, the verified Ed25519 host key for custom hosts and a unique master password of at least 16 characters. The CLI generates the [Key documents](../../../docs/resources/key.md), shows the exact Git diff and prints SSH registration instructions.

For a `github.com` remote with `gh` installed, approve the Git diff and choose whether to register the three deploy keys automatically. This requires permission to manage deploy keys on the empty private repository. Chomage grants read access to `git-reader` and write access to both `git-bootstrap` and `git-writer`. Decline to register keys manually, for example to leave the cluster writer disabled. The initial push needs the reader and bootstrap publisher.

`--no-push` keeps setup local. Run `chomage init --resume` in the checkout to finish publication. A retry reuses matching deploy keys. It never removes keys or changes their permissions. If registration stops midway, keys already added remain registered.

The initial commit contains the Cluster in `cluster.yaml`, the selected Registry in `registry-chomage.yaml` and encrypted Keys in `keys.yaml`. You can validate and recover it offline. In `chomage --validate --json`, `"valid":true` confirms the declarations are consistent. The existing `"draft":true` field indicates that no control plane is declared. Use `chomage --plan` to check installation prerequisites. Initialization needs no machine, Kubernetes access or registry login. Resume checks the original snapshot and refuses edits. Finish publication before editing the instance.

Run `chomage create registry` from the published checkout. Keep `chomage` selected and provide a read-only credential to [choose the first release](../../../docs/gitops.md#registry). Public registry discovery during init could reuse the same resolver in the future. For anonymous pulls today, declare [Application/chomage](../../../docs/resources/application.md) with its registry, package path, version and digest in Git before [first installation](../installation/README.md).
