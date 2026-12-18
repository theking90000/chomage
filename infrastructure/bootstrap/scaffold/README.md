# Instance initializer

Run `bootstrap init` in an empty directory or a fresh empty clone. Supply a directory to create it. Git needs a configured author and committer. The initializer embeds its template in the binary.

```sh
bootstrap init workshop
cd workshop
```

The prompts cover the cluster name, a private repository URL, the recovery method, optional dashboard access and whether to publish. Pressing Enter selects the directory name when valid, a local checkout when no origin exists, passphrase recovery, no dashboard writer and no push. The command creates one local commit on `main`.

## Start with a remote

Create an empty private repository on your Git host. Check its visibility there. Git can check its advertised refs but cannot establish a provider's visibility settings. Run `bootstrap init workshop` and paste the clone URL when prompted. For example, `git@forge.example.org:team/workshop.git` becomes `ssh://git@forge.example.org/team/workshop.git` for Flux. An explicit SSH URL can include a nonstandard port. The origin retains its supplied spelling. The local branch tracks `origin/main` even with `--no-push`. Git may show that upstream as gone until the first push or fetch populates the remote-tracking ref.

For a custom host supply the server's verified public Ed25519 host key, obtainable from a trusted administrator. GitHub's published Ed25519 key is built in. The interactive flow displays the public user keys for registration. Give Flux read-only access to this repository. Grant the bootstrap publisher repository write access. Only enable the optional dashboard writer if the dashboard should be able to push to the repository. No Git provider token is necessary.

The first publication checks the empty remote as the Flux reader, sends exactly the generated commit with the publisher key, reads it back using the Flux key, then verifies upstream tracking for main. A dashboard dry run checks the receive-pack handshake. Branch protection can still block a later edit. No force pushes, Git provider API or repository settings changes are performed.

Use `--no-push` to configure the remote offline. Run `bootstrap init --resume` in the unmodified initial checkout to finish after registering keys. Resume reuses the authenticated identities and verifies the initial tree. The alternative `--operator-git` uses preconfigured operator Git credentials for the initial publication and omits the dedicated publisher. An unprotected draft also uses the operator's Git client.

`--non-interactive` skips the setup questions, with recovery and push disabled unless selected. Use `--git-host-key` to provide a verified public key for a custom host. Explicit passphrase recovery still needs a private terminal or the private descriptor selected by `CHOMAGE_PASSPHRASE_FD`.

## Machine access

With recovery enabled, the initializer creates a separate Ed25519 key for initial Debian access. It prints the public line and commits it to `recovery/machine.pub`. Add that line to the new machine during provider provisioning. The private key stays in the encrypted bundle and private profile. Check the server host key separately through a trusted channel before enrollment.

## Optional dashboard access

Add `--dashboard-writer` to generate a separate SSH key for web edits. This option requires a repository and either key or passphrase recovery. The private key stays in the local profile and the encrypted bundle. Register only the public `dashboard-writer.pub` on your Git host with write access limited to this instance repository. Generation grants no remote permissions. The initial push uses the publisher. Flux keeps its own read-only key.

## Complete the instance

The generated [README](template/README.md) explains how to add verified trust anchors and one typed file per machine. The initial draft contains no live machines. When a remote is configured, the first commit includes `deploy/kustomization.yaml` and `deploy/inventory.yaml`. Flux reconciles `deploy/` on `main` and supplies the target namespace. The first sync applies only an empty inventory ConfigMap.

Manage applications directly in `deploy/` using native Kustomize resources or Flux `HelmRelease` manifests. Prepared Kustomize replacements can consume local inputs from `resources/services/` through an explicit directory reference. The optional example in `examples/` stays outside the active configuration. Review the rendered resources offline with `kubectl kustomize deploy`.

Recovery setup commits the encrypted `recovery/instance.age`, canonical public keys under `recovery/` and the public `.sops.yaml` rule. The bundle can recover only credentials sealed into it. Update it when adopting an existing cluster or rotating keys. Keep an independent copy of the master secret.

## Convert existing configuration

Inside an existing instance, `bootstrap init --split` verifies and converts its inline inventory in place. Review and commit the root file and both resource directories together. The command leaves the repository history and recovery files in place.

To start a separate checkout with only an existing public configuration, use the following command.

```sh
bootstrap init converted --from /path/to/chomage.yaml --non-interactive
```

This converts validated infrastructure configuration to the file layout and preserves the cluster name. A new `--repository` adds the empty inventory. To avoid losing applications, `--from` rejects a source with GitOps settings, service inputs, a local Kustomize index or a `deploy/` tree. It also rejects `.sops.yaml` or `recovery/` in the source directory and refuses to generate a replacement recovery identity. For an existing GitOps or protected instance, clone and recover the complete original repository.

If initialization stops partway through, preserve generated credentials and inspect the directory. Re-running `init` refuses to overwrite existing files. If Git cannot confirm an attempted publication, compare the local and remote commit IDs before retrying.
