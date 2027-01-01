# Set up your first cluster with chomage

Use `chomage` to describe your cluster in Git. Each change creates a local
commit. You decide when to apply it to your servers with `chomage-k8s`.

## Install the CLI

You need Git with your name and email configured, and Go 1.27.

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

The wizard creates a Git repository for one cluster. Your passphrase
unlocks the SSH and network keys stored in it.

The default private network is `10.68.0.0/24`. Choose another subnet if it
overlaps a network you use.

You can [add your first server during setup](init-example.md) or skip it
until you have SSH access. The operator is optional. It lets the cluster
[apply updates from Git](init-example.md#sync-from-git) while your computer is offline.

## Add a server

Run `chomage machine add` in the cluster repository. Choose **control plane**
for the first server or **worker** to add capacity.

For SSH, either provide an existing unencrypted private key or generate a
new pair. If you generate one, add the displayed public key to the SSH
user’s `~/.ssh/authorized_keys` on the server.

The WireGuard endpoint is the IPv4 address and UDP port other machines
use to reach this server. Chomage saves the server settings and encrypted
keys together in a file named after the host, such as `node01.yaml`.

## Apply your changes

Run [chomage-k8s](distributions.md#from-your-computer) on your computer.
It compares your servers with the Git commit you select, applies the
changes it can and reports what still needs your attention.

**Installing Talos erases the target disk.** Verify the server and its
SSH fingerprint before approving installation.

## Other commands

Run these from the repository root with no pending Git changes.

| To… | Run |
| --- | --- |
| Declare a [StoragePool](resources/storage.chomage.dev/storage-pool.md) on system storage or an existing partition | `chomage storage pool add` |
| Declare the [Storage application](applications/storage/README.md) | `chomage add storage` |
| Create [LocalStorageClass](applications/storage/local-storage-class.md) on a writable pool | `chomage storage class add` |
| Install [Portable Storage](applications/portable-storage/README.md) | `chomage add portable-storage` |
| Create a [PortableStorageClass](applications/portable-storage/portable-storage-class.md) | `chomage storage portable-class add` |
| Install [Remote Storage](applications/remote-storage/README.md), connect an [RcloneRemote](applications/remote-storage/rclone-remote.md) and publish a [RemoteStorageClass](applications/remote-storage/remote-storage-class.md) | `chomage add remote-storage` |
| Encrypt a file of up to 128 KiB and save it in Git | `chomage credential add` |
| Protect new credentials with a separate passphrase | `chomage identity create` |
| Add the operator and optionally [sync from Git](init-example.md#sync-from-git) | `chomage operator add` |
