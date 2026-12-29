# A complete chomage init example

Start with an empty directory and follow one run of [the setup wizard](setup.md). The cluster is `grove`, the first control plane is `cedar`, and the workstation is `desk`. This example includes the optional operator and Flux sync. The result is a local Git repository with two commits and 23 YAML files.

## Prepare the directory

Install `chomage` as described in [Set up a cluster repository](setup.md). Start outside the Chomage source checkout. This example keeps three input files in the parent directory, outside Git.

| File | Purpose |
| --- | --- |
| `cedar` | SSH private key authorized for root on the first server |
| `deploy` | Separate read-only SSH deploy key for the private infrastructure repository |
| `known_hosts` | Verified SSH host key entry for the Git server |

Use private keys without passphrases for these two inputs. The wizard asks for a **new passphrase** to protect your Chomage identity. Replace the documentation address and URL with your own when preparing a real installation.

For an **offline rehearsal only**, generate disposable inputs with OpenSSH in a fresh temporary directory. The simulated host key cannot authenticate a real Git server. Never deploy from this practice repository.

```sh
demo=$(mktemp -d) && cd "$demo" || exit 1
ssh-keygen -q -t ed25519 -N '' -f cedar
ssh-keygen -q -t ed25519 -N '' -f deploy
ssh-keygen -q -t ed25519 -N '' -f host
printf 'example.org %s\n' "$(cat host.pub)" > known_hosts
```

With the inputs ready, create the infrastructure directory and run the wizard once.

```sh
mkdir grove
cd grove
chomage init
```

## Interactive session

Press **Enter** to accept a value in brackets. The transcript marks those keystrokes as `Enter` and both invisible passphrase entries as `(hidden)`.

```text
$ chomage init
  ◆  Chomage  /  init

  │  Cluster name [grove] › Enter
  │  Identity name [personal] › Enter
  │  New passphrase › (hidden)
  │  Repeat passphrase › (hidden)

  ◆  Private network  /  workstation

  │  WireGuard subnet [10.70.0.0/24] › Enter
  │  Add the first control plane now? [Y/n] › y

  ◆  Machine  /  grove

  │  Hostname › cedar
  │  SSH address › 192.0.2.10
  │  SSH user [root] › Enter
  │  SSH private key file › ../cedar
  │  WireGuard IPv4 endpoint [192.0.2.10:51820] › Enter
  │  Assigned 10.70.0.2 on grove-net
  │  Declare the in-cluster operator? [y/N] › y

  ◆  Operator  /  grove

  │  Operator image [ghcr.io/theking90000/chomage/operator:main] › Enter
  │  Configure Flux to apply a Git branch over SSH? [y/N] › y
  │  Repository SSH URL › ssh://git@example.org/team/grove.git
  │  Branch [main] › Enter
  │  Read-only deploy key file › ../deploy
  │  Verified known_hosts file › ../known_hosts

  ◆  Review  /  local commit

  +  Identity/personal
  +  Network/grove-net
  +  Credential/desk-wireguard
  +  NetworkMember/desk
  +  Credential/grove-talos
  +  Credential/grove-secret
  +  Credential/grove-trust
  +  Credential/grove-etcd
  +  Credential/grove-kubernetes
  +  Cluster/grove
  +  EtcdConfiguration/grove-store
  +  KubernetesConfiguration/grove-services
  +  TalosConfiguration/control
  +  TalosConfiguration/worker
  +  Credential/cedar-wireguard
  +  NetworkMember/cedar
  +  Credential/cedar-ssh
  +  Machine/cedar
  +  TalosEnrollment/cedar
  +  Credential/grove-operator
  +  Credential/grove-deploy
  +  GitSync/grove-sync
  +  Operator/grove
  │  Commit these declarations? [Y/n] › y
✓ Committed locally. Review with git show --stat.
```

## Inspect Git

The first commit gives the editor an empty tree. The second contains every resource in the review. The log shows the newest commit first.

```text
$ git log --format=%s
chomage init: grove
Initialize Chomage repository

$ git status --short --branch
## main

$ git ls-files
cedar-1.yaml
cedar-2.yaml
cedar-ssh.yaml
cedar-wireguard.yaml
cedar.yaml
control.yaml
desk-wireguard.yaml
desk.yaml
grove-1.yaml
grove-deploy.yaml
grove-etcd.yaml
grove-kubernetes.yaml
grove-net.yaml
grove-operator.yaml
grove-secret.yaml
grove-services.yaml
grove-store.yaml
grove-sync.yaml
grove-talos.yaml
grove-trust.yaml
grove.yaml
personal.yaml
worker.yaml
```

The editor chooses filenames from resource names. When several kinds share a name, it appends a number to the next filename. References use the resource name, so all three declarations for `cedar` still use `metadata.name: cedar`.

## Read the declarations

The examples below group the generated files by purpose. Each comment names a separate file. Only the generated cluster ID has been replaced in these 12 declarations. The remaining files hold the protected identity and ten encrypted credentials.

### Cluster and roles

`grove.yaml` selects the workstation for management. The control plane uses both etcd and Kubernetes. The worker role is ready for a future `chomage machine add` even though this run created only one host.

```yaml
# grove.yaml
apiVersion: chomage.dev/v1
kind: Cluster
metadata:
  name: grove
spec:
  accessFrom: desk
  id: "<generated cluster ID>"
  secret: grove-secret
  talosCA: grove-talos
  trustdToken: grove-trust
---
# control.yaml
apiVersion: talos.chomage.dev/v1
kind: TalosConfiguration
metadata:
  name: control
spec:
  cluster: grove
  etcd: grove-store
  kubernetes: grove-services
  type: controlplane
---
# worker.yaml
apiVersion: talos.chomage.dev/v1
kind: TalosConfiguration
metadata:
  name: worker
spec:
  cluster: grove
  kubernetes: grove-services
  type: worker
---
# grove-store.yaml
apiVersion: etcd.chomage.dev/v1
kind: EtcdConfiguration
metadata:
  name: grove-store
spec:
  ca: grove-etcd
---
# grove-services.yaml
apiVersion: kubernetes.chomage.dev/v1
kind: KubernetesConfiguration
metadata:
  name: grove-services
spec:
  allowSchedulingOnControlPlanes: true
  credentials: grove-kubernetes
  podSubnets:
  - 10.32.0.0/16
  serviceSubnets:
  - 10.64.0.0/16
  version: 1.38.0
```

### Private network

The wizard assigns the first usable address to the workstation and the next to the server. The server also has a reachable UDP endpoint outside the private subnet.

```yaml
# grove-net.yaml
apiVersion: networking.chomage.dev/v1
kind: Network
metadata:
  name: grove-net
spec:
  subnet: 10.70.0.0/24
---
# desk.yaml
apiVersion: networking.chomage.dev/v1
kind: NetworkMember
metadata:
  name: desk
spec:
  address: 10.70.0.1
  key: desk-wireguard
  network: grove-net
---
# cedar.yaml
apiVersion: networking.chomage.dev/v1
kind: NetworkMember
metadata:
  name: cedar
spec:
  address: 10.70.0.2
  endpoint: 192.0.2.10:51820
  key: cedar-wireguard
  network: grove-net
```

### Machine and enrollment

The machine references an encrypted SSH key. The enrollment links the machine, network member and control-plane role. No SSH connection occurs during setup.

```yaml
# cedar-1.yaml
apiVersion: chomage.dev/v1
kind: Machine
metadata:
  name: cedar
spec:
  provisioning:
    ssh:
      address: 192.0.2.10
      key: cedar-ssh
      user: root
---
# cedar-2.yaml
apiVersion: talos.chomage.dev/v1
kind: TalosEnrollment
metadata:
  name: cedar
spec:
  configuration: control
  machine: cedar
  network:
    member: cedar
```

### Operator and Flux

The operator receives a separate age identity through `grove-operator`. That identity can open the deploy credential used by GitSync. The URL in GitSync configures Flux. It does not configure a local Git remote.

```yaml
# grove-1.yaml
apiVersion: operator.chomage.dev/v1
kind: Operator
metadata:
  name: grove
spec:
  identity: grove-operator
  image: ghcr.io/theking90000/chomage/operator:main
---
# grove-sync.yaml
apiVersion: git.chomage.dev/v1
kind: GitSync
metadata:
  name: grove-sync
spec:
  branch: main
  credentials: grove-deploy
  interval: 5m
  url: ssh://git@example.org/team/grove.git
```

### Protected files

`personal.yaml` holds the passphrase-protected age identity. The ten Credential files store base64-encoded age ciphertext. Here is the shape of the SSH credential with the ciphertext omitted.

```yaml
# cedar-ssh.yaml
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: cedar-ssh
spec:
  encrypted: "<base64-encoded age ciphertext>"
```

Keep the passphrase and original private keys out of Git. Review the commit with `git show --stat`. To proceed, see [the first sync](setup.md#optional-git-synchronization) and [applying the commit](setup.md#apply-separately). The wizard has neither pushed a branch nor installed a machine.
