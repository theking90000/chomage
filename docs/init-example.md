# Infrastructure repository

Start with [the workstation tools and a cluster identity](setup.md). Keep one cluster per private repository. `chomage init` creates an initial Git commit and records the reviewed declarations in a second commit. The workstation reads regular `.yaml` and `.yml` files throughout the selected commit. You can edit these files directly. For example, a network member and its encrypted key can share a file, separated by `---`.

Run CLI helpers at the repository root with tracked changes committed or stashed. Review manual edits with `git diff` and commit them yourself. The workstation reads committed content, including when you select an earlier revision with `-commit`.

## Sync from Git

The operator can run without Git synchronization, but when you declare a `GitSync`, it configures Flux to fetch the specified branch and apply its manifests to the cluster.

For continuous updates, `chomage add operator` can configure the operator and branch synchronization together. Choose a published chart tag, enable Flux synchronization and select a private repository and branch. Use `chomage git sync` to configure or repair read access later.

- With an authenticated `gh` installation, the interactive CLI can offer to create a private GitHub repository, register the deploy key and push after review.
- For an existing SSH repository, use a URL such as `ssh://git@example.org/team/prod.git`. Register the displayed public key with read-only access and provide verified SSH host keys when requested. Your personal push credentials are separate.

Check the destination and history before publishing. If you declined an automatic push, publish the reviewed commit to the selected branch using your Git remote. Run `chomage-k8s` against that same commit to bootstrap the operator, encrypted deploy credential and [GitSync](resources/git.chomage.dev/git-sync.md).

Flux applies manifests from the repository root. Keep unrelated YAML out of that tree. Restrict branch writers and protect reviews as a merge can change the running cluster. [GitWatch](applications/git-watch/README.md) can trigger an earlier refresh on push.

## Removal

Flux prunes resources it manages when they disappear from the tracked manifests. Removing a Package can uninstall an application, including the operator itself. Check each application's retention rules before removing it.

Workstation publication alone leaves previously published objects in place. Stopping [GitSync](resources/git.chomage.dev/git-sync.md#removing-resources) also leaves its remaining inventory in place. Neither action provides a data backup.
