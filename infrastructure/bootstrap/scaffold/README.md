# Instance initializer

Run `bootstrap init` in an empty directory or a fresh empty clone. Supply a directory to create it. Git needs a configured author and committer. The initializer embeds its template in the binary.

```sh
bootstrap init workshop
cd workshop
```

The prompts cover the cluster name, a private repository URL, the recovery method, optional dashboard access and whether to publish. Pressing Enter selects the directory name when valid, a local checkout when no origin exists, passphrase recovery, no dashboard writer and no push. The command creates one local commit on `main`.

## Start with a remote

Create an empty private repository at your Git host. Check its visibility there. Git can check its advertised refs, but cannot verify that a provider made it private. Configure SSH or a Git credential helper separately. Use a URL without credentials.

```sh
bootstrap init workshop --non-interactive \
  --repository https://git.example.org/team/workshop.git \
  --recovery passphrase --push
```

The checkout retains its original transport. Flux receives the matching `ssh://git@git.example.org/team/workshop.git` URL. The initializer checks for an empty remote before creating files and again just before pushing the exact verified commit. It never force-pushes. A changed destination, rewritten push URL, staged files or existing refs stop publication. The command checks the resulting remote commit and configures upstream tracking.

Use `--no-push` to skip the publication question. Local initialization works offline, including with a configured URL. `--non-interactive` skips all setup choices and defaults to no recovery and no push. Explicit passphrase recovery still needs a private terminal or the private file descriptor selected by `CHOMAGE_PASSPHRASE_FD`. Keep the passphrase or recovery key outside Git.

## Machine access

With recovery enabled, the initializer creates a separate Ed25519 key for initial Debian access. It prints only the public line. Add that line to the new machine during provider provisioning. The private key stays in the encrypted bundle and private profile. Check the server host key separately through a trusted channel before enrollment.

## Optional dashboard access

Add `--dashboard-writer` to generate a separate SSH key for web edits. This option requires a repository and either key or passphrase recovery. The private key stays in the local profile and the encrypted bundle. Register only the public `dashboard-writer.pub` on your Git host with write access limited to this instance repository. Generation grants no remote permissions. The initial push still uses your existing Git credentials. Flux keeps its own read-only key.

## Complete the instance

The generated [README](template/README.md) explains how to add verified trust anchors and one typed file per machine. The initial draft contains no live machines. When a remote is configured, the first commit includes `deploy/kustomization.yaml` and `deploy/inventory.yaml`. Flux reconciles `deploy/` on `main` and supplies the target namespace. The first sync applies only an empty inventory ConfigMap.

Manage applications directly in `deploy/` using native Kustomize resources or Flux `HelmRelease` manifests. Prepared Kustomize replacements can consume local inputs from `resources/services/` through an explicit directory reference. The optional example in `examples/` stays outside the active configuration. Review the rendered resources offline with `kubectl kustomize deploy`.

Recovery setup contributes only the encrypted `recovery/instance.age` and the public `.sops.yaml` rule to the commit. The bundle can recover only credentials sealed into it. Update it when adopting an existing cluster or rotating keys. Keep an independent copy of the master secret.

## Convert existing configuration

Inside an existing instance, `bootstrap init --split` verifies and converts its inline inventory in place. Review and commit the root file and both resource directories together. The command leaves the repository history and recovery files in place.

To start a separate checkout with only an existing public configuration, use the following command.

```sh
bootstrap init converted --from /path/to/chomage.yaml --non-interactive
```

This converts validated infrastructure configuration to the file layout and preserves the cluster name. A new `--repository` adds the empty inventory. To avoid losing applications, `--from` rejects a source with GitOps settings, service inputs, a local Kustomize index or a `deploy/` tree. It also rejects `.sops.yaml` or `recovery/` in the source directory and refuses to generate a replacement recovery identity. For an existing GitOps or protected instance, clone and recover the complete original repository.

If initialization stops partway through, preserve generated credentials and inspect the directory. Re-running `init` refuses to overwrite existing files. If Git cannot confirm an attempted publication, compare the local and remote commit IDs before retrying.
