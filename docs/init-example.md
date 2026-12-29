# A complete chomage init example

Start with an empty directory and follow one run of [the setup wizard](setup.md). The cluster is `grove`, the first control plane is `cedar`, and the workstation is `desk`. This example includes the optional operator and Flux sync. The result is a local Git repository with two commits and 23 declarations in four YAML files.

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

  │  WireGuard subnet [10.68.0.0/24] › Enter
  │  Add the first control plane now? [Y/n] › y

  ◆  Machine  /  grove

  │  Hostname › cedar
  │  SSH address › 192.0.2.10
  │  SSH user [root] › Enter
  │  SSH private key file › ../cedar
  │  WireGuard IPv4 endpoint [192.0.2.10:51820] › Enter
  │  Assigned 10.68.0.2 on grove-net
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
cedar.yaml
cluster.yaml
identities.yaml
network.yaml
```

The editor groups related declarations in one file and separates them with `---`. Each additional machine gets one file named after its hostname. For example, adding `pine` creates `pine.yaml`.

| File | Declarations | Contents |
| --- | ---: | --- |
| `cluster.yaml` | 14 | Cluster, etcd, Kubernetes, both Talos roles, operator, GitSync and their credentials |
| `network.yaml` | 3 | Network, workstation member and its WireGuard credential |
| `cedar.yaml` | 5 | Server network member, machine, enrollment and both server credentials |
| `identities.yaml` | 1 | Passphrase-protected identity |

## Read the declarations

The four files below come from this run. Placeholders replace the generated cluster ID, the encrypted identity and all ten credential ciphertexts. Keep the actual generated values in your repository.

### cluster.yaml

The control plane uses both etcd and Kubernetes. The worker role is ready for later machines. The operator receives a separate age identity through `grove-operator`. Its deploy credential lets Flux read the repository. The GitSync URL does not set a local Git remote.

```yaml
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: grove-talos
spec:
  encrypted: "<base64-encoded age ciphertext>"
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: grove-secret
spec:
  encrypted: "<base64-encoded age ciphertext>"
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: grove-trust
spec:
  encrypted: "<base64-encoded age ciphertext>"
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: grove-etcd
spec:
  encrypted: "<base64-encoded age ciphertext>"
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: grove-kubernetes
spec:
  encrypted: "<base64-encoded age ciphertext>"
---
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
apiVersion: etcd.chomage.dev/v1
kind: EtcdConfiguration
metadata:
  name: grove-store
spec:
  ca: grove-etcd
---
apiVersion: kubernetes.chomage.dev/v1
kind: KubernetesConfiguration
metadata:
  name: grove-services
spec:
  allowSchedulingOnControlPlanes: true
  credentials: grove-kubernetes
  podSubnets:
  - 10.244.0.0/16
  serviceSubnets:
  - 10.96.0.0/12
  version: 1.38.0
---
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
apiVersion: talos.chomage.dev/v1
kind: TalosConfiguration
metadata:
  name: worker
spec:
  cluster: grove
  kubernetes: grove-services
  type: worker
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: grove-operator
spec:
  encrypted: "<base64-encoded age ciphertext>"
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: grove-deploy
spec:
  encrypted: "<base64-encoded age ciphertext>"
---
apiVersion: git.chomage.dev/v1
kind: GitSync
metadata:
  name: grove-sync
spec:
  branch: main
  credentials: grove-deploy
  interval: 5m
  url: ssh://git@example.org/team/grove.git
---
apiVersion: operator.chomage.dev/v1
kind: Operator
metadata:
  name: grove
spec:
  identity: grove-operator
  image: ghcr.io/theking90000/chomage/operator:main
```

### network.yaml

The workstation gets the first usable address. Its member name `desk` matches the cluster’s `accessFrom` field.

```yaml
apiVersion: networking.chomage.dev/v1
kind: Network
metadata:
  name: grove-net
spec:
  subnet: 10.68.0.0/24
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: desk-wireguard
spec:
  encrypted: "<base64-encoded age ciphertext>"
---
apiVersion: networking.chomage.dev/v1
kind: NetworkMember
metadata:
  name: desk
spec:
  address: 10.68.0.1
  key: desk-wireguard
  network: grove-net
```

### cedar.yaml

The server gets the next address. The enrollment links the machine, network member and control-plane role. No SSH connection occurs during setup.

```yaml
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: cedar-wireguard
spec:
  encrypted: "<base64-encoded age ciphertext>"
---
apiVersion: networking.chomage.dev/v1
kind: NetworkMember
metadata:
  name: cedar
spec:
  address: 10.68.0.2
  endpoint: 192.0.2.10:51820
  key: cedar-wireguard
  network: grove-net
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: cedar-ssh
spec:
  encrypted: "<base64-encoded age ciphertext>"
---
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

### identities.yaml

Run `chomage identity create` to append another identity. With `chomage credential add`, a standalone credential goes beside the identity that protects it. Keep passphrases and original private keys outside Git.

```yaml
apiVersion: credentials.chomage.dev/v1
kind: Identity
metadata:
  name: personal
spec:
  encryptionMode: passphrase
  identity: "<armored age file>"
```

Review the commit with `git show --stat`. See [the first sync](setup.md#optional-git-synchronization) and [applying the commit](setup.md#apply-separately) for next steps. The wizard leaves deployment and pushing to you.
