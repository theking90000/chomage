# Start a new instance

Create an empty private Git repository, then initialize the instance on your workstation.

```sh
chomage init workshop
```

Chomage creates the `workshop` directory. The [Cluster](../resources/core/cluster.md) takes its name from the directory unless you specify `--name`. You can also run `chomage init` inside an empty clone.

Enter the repository URL when prompted or pass it with `--repository`. For Git servers other than GitHub.com, verify the server’s Ed25519 public host key independently and supply it at the prompt or with `--git-host-key`.

Choose a unique master password of at least 16 characters. Keep it somewhere you can access if you lose your workstation. You’ll need it and a trusted copy of the repository to [recover access](recovery-check.md).

## Publish the first commit

Review the proposed Cluster, [Registry](../resources/core/registry.md) and encrypted [Keys](../resources/core/key.md). The CLI displays the public keys to register with your Git host.

| Key | Repository access | Used by |
| --- | --- | --- |
| `git-reader` | Read | [Flux](../integrations/flux.md) and the CLI |
| `git-bootstrap` | Write | The CLI when you publish edits |
| `git-writer` | Write | The [editor](../applications/editor.md), if you want applications to publish edits |

Register `git-reader` and `git-bootstrap` before approving the push. On GitHub.com, you can instead let Chomage register all three keys through `gh` after approval.

To commit locally and publish later, start with `chomage init workshop --no-push`. Run `chomage init --resume` inside `workshop` before making any edits. If registration was interrupted, the CLI reuses matching deploy keys and leaves the ones already registered in place.

## Choose a Chomage release

Once the first commit is on `main`, open the instance directory and select the release to install.

```sh
cd workshop
chomage create registry
```

Choose the Registry that hosts Chomage and supply a read-only credential. The CLI suggests `chomage` when it is the only Registry. For GitHub Container Registry, the CLI can help you set up a token with `read:packages` using `gh`.

Answer yes when asked to look for the first Chomage release. The CLI proposes the highest stable release it can use from that Registry. It skips discovery if `Application/chomage` already exists. Review the version, digest and encrypted credential before approving the commit. If the registry allows anonymous pulls, you can leave the username blank and declare [Application/chomage](../resources/core/application.md#the-chomage-platform) yourself.

You can now [declare your first control plane](create.md#declare-your-first-control-plane).
