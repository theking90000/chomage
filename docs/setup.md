# Set up your first cluster with `chomage`

`chomage` saves your cluster settings in a local Git repository. You can try it
without a server. Nothing gets pushed or installed when you run these commands.

## Install the CLI

You need Git with your name and email configured, and Go 1.27.
Skip this step if you already have `chomage` on your PATH.

```sh
mkdir -p "$HOME/.local/bin"
git clone https://github.com/theking90000/chomage.git
(cd chomage && go build -o "$HOME/.local/bin/chomage" ./cmd/chomage)
export PATH="$HOME/.local/bin:$PATH"
```

## Create a repository

Use a separate directory for each cluster.

```sh
mkdir prod
cd prod
chomage init
```

Press **Enter** to accept a suggested answer in brackets.

- **Cluster and identity** — Keep `prod` and `personal`. Save your new passphrase in a password manager. You’ll need it to unlock your encrypted keys.
- **Private network** — Keep `10.68.0.0/24` unless it overlaps a network you use.
- **First control plane** — This is the first server that will run Kubernetes. Answer **n** if you don’t have one yet. Otherwise, follow the [example with a server](init-example.md).
- **In-cluster operator** — Answer **n** for now. You can set up automatic updates later.
- **Commit** — Review the list and answer **y** to save.

Run `git show --stat` to see what you saved. You’ll find shared settings in
`cluster.yaml`, private network settings in `network.yaml`, your protected
identity in `identities.yaml` and one file per server, such as `node01.yaml`.

## Add a server

From the repository directory, run `chomage machine add`. Choose **control plane**
for your first server or **worker** to add capacity to an existing cluster.

Enter the server’s SSH address and username. If you generate a key, copy the
whole `ssh-ed25519` line into that user’s `~/.ssh/authorized_keys` on the server
before continuing. To reuse a key, answer **n** and give the path to its
unencrypted private key. Keep the original outside Git.

For the WireGuard endpoint, enter the IPv4 address and UDP port other machines
can reach. Confirm to save the server in a new local commit.

## Apply your changes

Use [chomage-k8s from your computer](distributions.md#from-your-computer)
to apply the saved configuration. **Installing Talos erases the target disk.**
Check the server and its SSH fingerprint before approving installation.

## Other commands

Run these from the repository root with no pending Git changes.
Each confirmed change creates a local commit.

| To… | Run |
| --- | --- |
| Encrypt a file of up to 128 KiB and save it in Git | `chomage credential add` |
| Create another identity for future credentials | `chomage identity create` |
| Add the operator and optionally [sync from Git](init-example.md#sync-from-git) | `chomage operator add` |
