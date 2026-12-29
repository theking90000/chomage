# Set up a cluster repository

Use `chomage` to prepare **one cluster per Git repository**. It writes local commits. It never logs in to your servers, installs Talos, contacts a cluster or pushes a branch.

[Follow a complete interactive session](init-example.md) from an empty directory through the two commits and four files containing 23 declarations.

## Start a repository

Install Git and configure your Git author name and email. With Go 1.27, run the following in the Chomage source checkout and put the resulting binary on your PATH.

```sh
go install ./cmd/chomage
```

To build the helper alongside both distributions, run `make build` from the source checkout. The helper is available at `bin/chomage`.

Choose a separate directory for the infrastructure repository.

```sh
mkdir prod
cd prod
chomage init
git log --oneline
```

1. Accept the default cluster name `prod` or enter your own. Name your [Identity](resources/credentials.chomage.dev/identity.md). Keep the passphrase in a password manager. It protects the age key that unlocks your cluster credentials. Losing it can prevent recovery.
2. Choose a private IPv4 subnet for WireGuard. The default is `10.68.0.0/24`. Use a /16 to /30 that avoids your existing networks and the pod and service ranges `10.244.0.0/16` and `10.96.0.0/12`. The management member `workstation` gets the first usable address.
3. Add a first control plane now or later. The suggested hostname starts at `node01` and advances to the first free number. You can type a custom hostname instead. Supply the SSH host, login, path to an authorized private key without a passphrase, and a reachable IPv4 WireGuard endpoint. Keep key files **outside the repository**. The wizard encrypts keys before creating declarations.
4. Optionally configure the [Operator](resources/operator.chomage.dev/operator.md). Review the resource names and confirm the commit.

In a new directory, `init` runs Git init and creates an empty baseline commit before prompting. The [Git editor](../packages/git/editor) reads this commit and produces the setup patch. Confirmation creates a second commit with the cluster identity, separate Talos, etcd and Kubernetes credentials, network and role configurations, and your optional choices. Cancelling leaves the baseline so you can rerun `init`. Existing repositories keep their history. A second cluster is rejected.

The editor groups YAML documents by purpose. `cluster.yaml` contains the shared configuration, optional operator and GitSync, and their credentials. `network.yaml` contains the network and workstation settings. `identities.yaml` holds the identities and separately added credentials. Each machine gets one file such as `node01.yaml` with its network member, machine, enrollment, SSH key and WireGuard key. Keys are encrypted. If a filename is already tracked, the editor chooses a numbered alternative.

## Add resources later

Run these commands from the repository root with a clean index and no tracked edits. Each confirmed operation creates one local commit. The wizard leaves unrelated untracked files alone.

| Command | What it adds |
| --- | --- |
| `chomage machine add` | A [Machine](resources/chomage.dev/machine.md), encrypted SSH and WireGuard keys, the next available network address and a [TalosEnrollment](resources/talos.chomage.dev/talos-enrollment.md). Select control plane for your first host. |
| `chomage credential add` | An encrypted [Credential](resources/credentials.chomage.dev/credential.md) from a nonempty file up to 128 KiB. |
| `chomage identity create` | An independent passphrase-protected age identity. Existing credentials keep their original recipients. |
| `chomage operator add` | The single operator declaration and optional GitSync configuration if you skipped the operator during setup. |

When several identities exist, select which one should unlock the new credentials. Use the same identity for related changes or unlock all required identities when applying the commit. The wizard expects its generated hybrid age identities and the shared `control` and `worker` configurations.

## Optional Git synchronization

Choose an operator build that supports GitSync. Supply an SSH URL such as `ssh://git@example.org/team/prod.git`, a branch, a dedicated read-only deploy key without a passphrase and a verified OpenSSH known_hosts file. The wizard creates a separate operator identity for the deploy credential. GitSync asks Flux to apply the repository root every five minutes.

Review and push the branch to a private remote yourself. Configure the remote separately with Git. The first sync needs a trusted bootstrap step. Once the operator and its CRDs are installed, create the encrypted deploy Credential and GitSync in the cluster. For the default cluster name, use the declarations for `Credential/prod-deploy` and `GitSync/prod-sync`. The CLI only prepares these files.

## Apply separately

Review changes with `git show --stat`. Use [chomage-k8s](distributions.md#from-your-computer) when you are ready to act on a commit. **Talos installation erases the target disk.** Verify the machine and SSH fingerprint before approving installation.
