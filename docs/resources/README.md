# Resource API

Each resource describes one part of your installation. Use the same name to refer to it wherever you need it.

[Edge](../applications/edge/edge.md) groups selected node addresses for consumers such as DNS.

[Domain](../applications/dns/domain.md) selects an existing DNS zone and its provider.
[DNSBinding](../applications/dns/dns-binding.md) publishes one value or follows an Edge.
[Certificate](../applications/certs/certificate.md) requests a TLS Secret in its namespace.

[Ingress](../applications/ingress/README.md) uses four Gateway API resources.

- [GatewayClass](../applications/ingress/gateway-class.md) identifies the Ingress controller.
- [Gateway](../applications/ingress/gateway.md) exposes listeners for an Edge.
- [HTTPRoute](../applications/ingress/http-route.md) maps hostnames and paths to Services.
- [ReferenceGrant](../applications/ingress/reference-grant.md) authorizes cross-namespace Secret references.

[Storage](../applications/storage/README.md) publishes local persistent volumes.

- [LocalStorageClass](../applications/storage/local-storage-class.md) offers a StoragePool through a Kubernetes StorageClass.
- [RcloneRemote](../applications/remote-storage/rclone-remote.md) requests the rclone configuration for a named remote.
- [RemoteStorageClass](../applications/remote-storage/remote-storage-class.md) publishes a shared or per-claim path through CSI.

[Portable Storage](../applications/portable-storage/README.md) keeps the PVC and PV identity across placements.

- [PortableStorageClass](../applications/portable-storage/portable-storage-class.md) selects pools and a backup policy.
- [PortableVolume](../applications/portable-storage/portable-volume.md) tracks placement, recovery and local copies.

[Backup](../applications/backup/README.md) provides a cluster-wide repository and two namespaced operations.

- [BackupRepository](../applications/backup/backup-repository.md) connects to a Restic repository and can initialize it if missing.
- [Backup](../applications/backup/backup.md) takes one snapshot of a filesystem volume.
- [Restore](../applications/backup/restore.md) recovers a snapshot into an empty PVC.

## One server

In the examples, `node01` is a server at home. Its [enrollment](talos.chomage.dev/talos-enrollment.md) brings together three choices.

```text
              node01
                 |
     +-----------+-----------+
     |           |           |
  Machine     Network       Role
              member
     |           |           |
   node01      node01     control
```

- [Machine](chomage.dev/machine.md) identifies the server and supplies its SSH connection details.
- [NetworkMember](networking.chomage.dev/network-member.md) gives it a private address on the network `prod-net`.
- [TalosConfiguration](talos.chomage.dev/talos-configuration.md) assigns it a control-plane role in the cluster `prod`.

The machine and network member both use the name `node01`. The enrollment links them explicitly, so you can also give them different names.

## Shared settings

A second server, `node02`, joins the same network and cluster as a worker. It needs its own address and key. Both servers use the Kubernetes settings named `prod-services`.

```text
   node01                      node02
     |                           |
  control                      worker
     |                           |
     +---- prod-services --------+
           Kubernetes settings
```

Changing the Kubernetes version in `prod-services` affects both servers. Changing the SSH address on `node01` affects only that machine.

## API groups

Choose a resource below for its fields, examples and constraints. The group name is the part of `apiVersion` before `/v1`.

### chomage.dev

- [Machine](chomage.dev/machine.md) identifies a server you already have.
- [Cluster](chomage.dev/cluster.md) gives a group of servers a shared identity.

### credentials.chomage.dev

- [Credential](credentials.chomage.dev/credential.md) holds an encrypted password, key or other value.
- [Identity](credentials.chomage.dev/identity.md) holds a key that can unlock those values.

### etcd.chomage.dev

- [EtcdConfiguration](etcd.chomage.dev/etcd-configuration.md) selects the credential that etcd uses to sign certificates.

### git.chomage.dev

- [GitSync](git.chomage.dev/git-sync.md) tells Flux which Git branch to fetch and apply.

### kubernetes.chomage.dev

- [KubernetesConfiguration](kubernetes.chomage.dev/kubernetes-configuration.md) sets the Kubernetes version, address ranges and credentials.

### networking.chomage.dev

- [Network](networking.chomage.dev/network.md) sets the address range for your private network.
- [NetworkMember](networking.chomage.dev/network-member.md) gives one participant an address and a key on that network.
- [FirewallPolicy](networking.chomage.dev/firewall-policy.md) selects nodes and pods by label to maintain per-machine firewall rules.
- [FirewallRule](networking.chomage.dev/firewall-rule.md) allows traffic to host ports on one Talos machine.

### packages.chomage.dev

- [Repository and Package](packages.chomage.dev/package.md) select OCI Helm charts and their configuration.

### storage.chomage.dev

- [StoragePool](storage.chomage.dev/storage-pool.md) uses a system directory or mounts an existing partition on a selected machine.

### talos.chomage.dev

- [TalosConfiguration](talos.chomage.dev/talos-configuration.md) defines a role you can share across servers.
- [TalosEnrollment](talos.chomage.dev/talos-enrollment.md) assigns a role and a network member to a particular server.
