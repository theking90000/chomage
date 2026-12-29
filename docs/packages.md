# Agents and packages

A package gives Chomage a particular capability. For example, the Network package lets you describe a private network. Its agent works out the connections each member needs.

## Private connections

You choose a private address for each machine. Chomage uses those addresses and the keys you supply to configure encrypted WireGuard connections.

```text
       Private network "prod-net"

     workstation     10.68.0.1
     node01          10.68.0.2
     node02          10.68.0.3
```

If two machines can only make outgoing connections, you can designate a third machine to relay traffic between them. See [NetworkMember](resources/networking.chomage.dev/network-member.md) for the connection settings.

## Machines and roles

You can give several machines the same job. In a Kubernetes cluster, the **control plane** manages the cluster and **workers** provide capacity for workloads.

```text
       Cluster "prod"
              |
       +------+------+
       |             |
  Control plane    Workers
       |             |
     node01      +---+---+
                 |       |
               node02  node03
```

Here, `node02` and `node03` share a worker configuration. Each has its own network address and login details. Chomage uses the shared role and the individual machine settings to configure Talos Linux on each server.

An [enrollment](resources/talos.chomage.dev/talos-enrollment.md) assigns a role to a machine. **Installing Talos erases the system disk and requires your approval.**

## Access and recovery

You can refer to an encrypted key by name wherever it is needed. A [Credential](resources/credentials.chomage.dev/credential.md) holds the encrypted value. An [Identity](resources/credentials.chomage.dev/identity.md) can unlock it.

Keep a copy of your setup, the keys needed to recover access and backups of your data somewhere you can reach independently of the cluster.
