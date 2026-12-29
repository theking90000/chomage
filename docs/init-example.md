# Example: set up prod with one server

After [installing the CLI](setup.md#install-the-cli), open a terminal in the
directory where you want to keep your cluster repositories.

```sh
mkdir prod
cd prod
chomage init
```

Replace `192.0.2.10` with your server’s IPv4 address. Press **Enter** for
defaults. When the public key appears, copy the full line to the server
before continuing.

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

Optional. If you want Flux to apply changes you push to Git, run
`chomage operator add` in the same directory and unlock your identity with your passphrase. Have a private Git repository
ready. Use a published operator chart version and your own repository URL.

```text
  ◆  Operator  /  prod

  │  Chart repository name [official] › Enter
  │  OCI repository URL [oci://ghcr.io/theking90000/chomage] › Enter
  │  Operator chart version › 0.1.42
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

The deploy key lets Flux read your repository. The `known_hosts` file lets
it verify the Git server. Use a file containing the host key you verified
with your Git provider.

Confirm the commit. To publish it, replace the example URL below with your
empty repository’s SSH URL. Skip the first command if you already have an
`origin` remote.

```sh
git remote add origin ssh://git@example.org/team/prod.git
git push -u origin main
```

**The first sync needs a manual step.** Once the operator and its resource
types are installed, apply the `Credential` named `prod-deploy` and the
[GitSync](resources/git.chomage.dev/git-sync.md) named `prod-sync` from
`cluster.yaml` to the cluster. Flux then checks `main` every five minutes.
