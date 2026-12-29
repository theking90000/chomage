# Example: set up prod with one server

```sh
mkdir prod
cd prod
chomage init
```

```text
  ◆  Chomage  /  init

  │  Cluster name [prod] › Enter
  │  Identity name [personal] › Enter
  │  New passphrase › (hidden)
  │  Repeat passphrase › (hidden)

  ◆  Private network  /  workstation

  │  WireGuard subnet [10.68.0.0/24] › Enter
  │  Add the first control plane now? [Y/n] › y

  ◆  Machine  /  prod

  │  Hostname [node01] › Enter
  │  SSH address › 192.0.2.10
  │  SSH user [root] › Enter
  │  Generate a new SSH key? [Y/n] › Enter

  ✓  Generated an Ed25519 key pair.
  │  Add this public key to the SSH user’s ~/.ssh/authorized_keys on the machine.

ssh-ed25519 <public-key> chomage-node01

  │  Continue? [Y/n] › Enter
  │  WireGuard IPv4 endpoint [192.0.2.10:51820] › Enter
  │  Assigned 10.68.0.2 on prod-net
  │  Declare the in-cluster operator? [y/N] › n

  ◆  Review  /  local commit

  … list of changes …
  │  Commit these declarations? [Y/n] › y
✓ Committed locally. Review with git show --stat.
```

## What changed?

The CLI hasn’t connected to your server. Git now has an initial empty commit and a second
commit with your settings.

```text
$ git log --format=%s
chomage init: prod
Initialize Chomage repository

$ git status --short --branch
## main

$ git ls-files
cluster.yaml
identities.yaml
network.yaml
node01.yaml
```

Your computer gets `10.68.0.1` and `node01` gets `10.68.0.2` on the private
network. To add another server, run `chomage machine add`. Accepting the
next suggested name creates `node02.yaml`.

[Apply the saved configuration](setup.md#apply-your-changes) when you’re ready.

## Sync from Git

To have Flux automatically apply changes from a Git branch, run
`chomage operator add`. You’ll need a published operator chart tag,
the repository’s SSH URL and a verified SSH host key for the Git server.

```text
  ◆  Operator  /  prod

  │  Chart repository name [official] › Enter
  │  OCI repository URL [oci://ghcr.io/theking90000/chomage/charts] › Enter
  │  Operator chart tag [main] › Enter
  │  Configure Flux to apply a Git branch over SSH? [y/N] › y
  │  Repository SSH URL › ssh://git@example.org/team/prod.git
  │  Branch [main] › Enter
  │  Generate a new SSH deploy key? [Y/n] › Enter

  ✓  Generated an Ed25519 key pair.
  │  Register this public key as a read-only deploy key on the Git repository.

ssh-ed25519 <public-key> chomage-prod-deploy

  │  Continue? [Y/n] › Enter
  │  Verified known_hosts file › ../known_hosts

```

The deploy key gives Flux read-only access. Your own Git remote is separate.

```sh
git remote add origin ssh://git@example.org/team/prod.git
git push -u origin main
```

For the first sync, install the operator, then apply two entries from
`cluster.yaml` to the cluster. The `prod-deploy` credential gives Flux the
SSH key. [GitSync](resources/git.chomage.dev/git-sync.md) `prod-sync` tells
Flux to check `main` every five minutes.
