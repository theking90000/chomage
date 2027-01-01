# Resource API

Each declaration has an API version, kind and name. Namespaced resources also belong to a namespace. A reference selects an object by its declared identity, independently of the filename. See [How it works](../packages.md) for an example.

## Application resources

Install the corresponding [application](../applications/README.md) to use its resources. The links below open the reference alongside the application that provides the behavior.

| API group | Application | Resources |
| --- | --- | --- |
| `edge.chomage.dev` | [Address tracking](../applications/edge/README.md) | [Edge](../applications/edge/edge.md) |
| `dns.chomage.dev` | [DNS](../applications/dns/README.md) | [Domain](../applications/dns/domain.md), [DNSBinding](../applications/dns/dns-binding.md) |
| `certs.chomage.dev` | [Certs](../applications/certs/README.md) | [Certificate](../applications/certs/certificate.md) |
| `sso.chomage.dev` | [Single sign-on](../applications/sso/README.md) | [OIDCClient](../applications/sso/oidc-client.md), [SSOGroup](../applications/sso/sso-group.md), [SSOUser](../applications/sso/sso-user.md) |
| `gateway.networking.k8s.io` | [Ingress](../applications/ingress/README.md) | [HTTPRoute](../applications/ingress/http-route.md), [TCPRoute](../applications/ingress/tcp-route.md), [UDPRoute](../applications/ingress/udp-route.md), [TLSRoute](../applications/ingress/tls-route.md), [ReferenceGrant](../applications/ingress/reference-grant.md) |
| `git.chomage.dev` | [Push notifications](../applications/git-watch/README.md) | [GitWatch](../applications/git-watch/git-watch.md) |
| `storage.chomage.dev` | [Storage](../applications/storage/README.md) | [LocalStorageClass](../applications/storage/local-storage-class.md) |
| `storage.chomage.dev` | [Portable Storage](../applications/portable-storage/README.md) | [PortableStorageClass](../applications/portable-storage/portable-storage-class.md), [PortableVolume](../applications/portable-storage/portable-volume.md) |
| `storage.chomage.dev` | [Remote Storage](../applications/remote-storage/README.md) | [RcloneRemote](../applications/remote-storage/rclone-remote.md), [RemoteStorageClass](../applications/remote-storage/remote-storage-class.md) |
| `backup.chomage.dev` | [Backup](../applications/backup/README.md) | [BackupRepository](../applications/backup/backup-repository.md), [Backup](../applications/backup/backup.md), [Restore](../applications/backup/restore.md) |
| `backup.chomage.dev` | [Backup Scheduler](../applications/backup-scheduler/README.md) | [BackupPolicy](../applications/backup-scheduler/backup-policy.md) |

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
