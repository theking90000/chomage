# A complete chomage init example

Start with an empty directory and follow one run of [the setup wizard](setup.md). The cluster is `prod`, the first control plane is `node01`, and the management member is `workstation`. This example includes the optional operator and Flux sync. The result is a local Git repository with two commits and 24 declarations in four YAML files. Replace the example chart version `0.1.42` with a published version.

## Prepare the directory

Install `chomage` as described in [Set up a cluster repository](setup.md). Start outside the Chomage source checkout. This example generates two independent SSH keys in the wizard. For a real setup, replace the example address and URL and prepare a verified `known_hosts` file for the Git server. You will need access to the machine’s SSH account and the repository’s deploy key settings to register the public keys.

For an **offline rehearsal only**, simulate the Git server’s host key with OpenSSH in a fresh temporary directory. The simulated host key cannot authenticate a real Git server. Never deploy from this practice repository.

```sh
demo=$(mktemp -d) && cd "$demo" || exit 1
ssh-keygen -q -t ed25519 -N '' -f host
printf 'example.org %s\n' "$(cat host.pub)" > known_hosts
```

With the inputs ready, create the infrastructure directory and run the wizard once.

```sh
mkdir prod
cd prod
chomage init
```

## Interactive session

Press **Enter** to accept a value in brackets. The transcript marks those keystrokes as `Enter` and both invisible passphrase entries as `(hidden)`. The public keys are abbreviated here. Copy each complete `ssh-ed25519` line from your own terminal. For an offline rehearsal, skip registration and press Enter to continue.

```text
$ chomage init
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
  │  Declare the in-cluster operator? [y/N] › y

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

  ◆  Review  /  local commit

  +  Identity/personal
  +  Network/prod-net
  +  Credential/workstation-wireguard
  +  NetworkMember/workstation
  +  Credential/prod-talos
  +  Credential/prod-secret
  +  Credential/prod-trust
  +  Credential/prod-etcd
  +  Credential/prod-kubernetes
  +  Cluster/prod
  +  EtcdConfiguration/prod-store
  +  KubernetesConfiguration/prod-services
  +  TalosConfiguration/control
  +  TalosConfiguration/worker
  +  Credential/node01-wireguard
  +  NetworkMember/node01
  +  Credential/node01-ssh
  +  Machine/node01
  +  TalosEnrollment/node01
  +  Repository/official
  +  Credential/prod-operator
  +  Credential/prod-deploy
  +  GitSync/prod-sync
  +  Package/chomage-operator
  │  Commit these declarations? [Y/n] › y
✓ Committed locally. Review with git show --stat.
```

### Using existing keys instead

You can choose independently for each key. To import both, answer `n` at the two generation prompts. Supply separate, unencrypted private key files whose public keys are already authorized.

```text
  │  Generate a new SSH key? [Y/n] › n
  │  SSH private key file › ~/.ssh/node01

  │  Generate a new SSH deploy key? [Y/n] › n
  │  SSH deploy private key file › ~/.ssh/prod-deploy
  │  Verified known_hosts file › ../known_hosts
```

## Inspect Git

The first commit gives the editor an empty tree. The second contains every resource in the review. The log shows the newest commit first.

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

The editor groups related declarations in one file and separates them with `---`. Each additional machine gets one file named after its hostname. For example, adding `node02` creates `node02.yaml`.

| File | Declarations | Contents |
| --- | ---: | --- |
| `cluster.yaml` | 15 | Cluster, etcd, Kubernetes, both Talos roles, chart repository, operator package, GitSync and their credentials |
| `network.yaml` | 3 | Network, workstation member and its WireGuard credential |
| `node01.yaml` | 5 | Server network member, machine, enrollment and both server credentials |
| `identities.yaml` | 1 | Passphrase-protected identity |

## Read the declarations

The four files below come from this run. Placeholders replace the generated cluster ID, the encrypted identity and all ten credential ciphertexts. Keep the actual generated values in your repository.

### cluster.yaml

The control plane uses both etcd and Kubernetes. The worker role is ready for later machines. The operator receives a separate age identity through `prod-operator`. Its deploy credential lets Flux read the repository. The GitSync URL does not set a local Git remote.

```yaml
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: prod-talos
spec:
  encrypted: "<base64-encoded age ciphertext>"
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: prod-secret
spec:
  encrypted: "<base64-encoded age ciphertext>"
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: prod-trust
spec:
  encrypted: "<base64-encoded age ciphertext>"
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: prod-etcd
spec:
  encrypted: "<base64-encoded age ciphertext>"
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: prod-kubernetes
spec:
  encrypted: "<base64-encoded age ciphertext>"
---
apiVersion: chomage.dev/v1
kind: Cluster
metadata:
  name: prod
spec:
  accessFrom: workstation
  id: "<generated cluster ID>"
  secret: prod-secret
  talosCA: prod-talos
  trustdToken: prod-trust
---
apiVersion: etcd.chomage.dev/v1
kind: EtcdConfiguration
metadata:
  name: prod-store
spec:
  ca: prod-etcd
---
apiVersion: kubernetes.chomage.dev/v1
kind: KubernetesConfiguration
metadata:
  name: prod-services
spec:
  allowSchedulingOnControlPlanes: true
  credentials: prod-kubernetes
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
  cluster: prod
  etcd: prod-store
  kubernetes: prod-services
  type: controlplane
---
apiVersion: talos.chomage.dev/v1
kind: TalosConfiguration
metadata:
  name: worker
spec:
  cluster: prod
  kubernetes: prod-services
  type: worker
---
apiVersion: packages.chomage.dev/v1
kind: Repository
metadata:
  name: official
spec:
  url: oci://ghcr.io/theking90000/chomage
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: prod-operator
spec:
  encrypted: "<base64-encoded age ciphertext>"
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: prod-deploy
spec:
  encrypted: "<base64-encoded age ciphertext>"
---
apiVersion: git.chomage.dev/v1
kind: GitSync
metadata:
  name: prod-sync
spec:
  branch: main
  credentials: prod-deploy
  interval: 5m
  url: ssh://git@example.org/team/prod.git
---
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: chomage-operator
spec:
  chart: chomage-operator
  repositoryRef:
    name: official
  values:
    identity:
      credential: prod-operator
  version: "0.1.42"
```

### network.yaml

The workstation gets the first usable address. Its member name `workstation` matches the cluster’s `accessFrom` field.

```yaml
apiVersion: networking.chomage.dev/v1
kind: Network
metadata:
  name: prod-net
spec:
  subnet: 10.68.0.0/24
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: workstation-wireguard
spec:
  encrypted: "<base64-encoded age ciphertext>"
---
apiVersion: networking.chomage.dev/v1
kind: NetworkMember
metadata:
  name: workstation
spec:
  address: 10.68.0.1
  key: workstation-wireguard
  network: prod-net
```

### node01.yaml

The server gets the next address. The enrollment links the machine, network member and control-plane role. No SSH connection occurs during setup.

```yaml
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: node01-wireguard
spec:
  encrypted: "<base64-encoded age ciphertext>"
---
apiVersion: networking.chomage.dev/v1
kind: NetworkMember
metadata:
  name: node01
spec:
  address: 10.68.0.2
  endpoint: 192.0.2.10:51820
  key: node01-wireguard
  network: prod-net
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: node01-ssh
spec:
  encrypted: "<base64-encoded age ciphertext>"
---
apiVersion: chomage.dev/v1
kind: Machine
metadata:
  name: node01
spec:
  provisioning:
    ssh:
      address: 192.0.2.10
      key: node01-ssh
      user: root
---
apiVersion: talos.chomage.dev/v1
kind: TalosEnrollment
metadata:
  name: node01
spec:
  configuration: control
  machine: node01
  network:
    member: node01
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
