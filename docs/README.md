# Chomage

Chomage provides declarative infrastructure management with Kubernetes. A Git repository describes your machines, their private network and the applications they run. Chomage compares that description with the running infrastructure and corrects differences. This process is called **reconciliation**.

**Planning a move from Docker Compose?** Automatic installation replaces Debian on a supported KVM guest and erases its disk. Start with a spare VM. Existing containers and data need a separate migration. Kubernetes runs your workloads, and [Ingress](applications/ingress/README.md) routes to Kubernetes Services. A Compose container on another host does not become a backend automatically.

## Your infrastructure

A cluster is a group of machines managed as one installation. It can start with one virtual machine. A server at home and a rented server can share the same private network even when they are in different locations.

```text
                  Private network
                  10.68.0.0/24
                         │
  workstation ───────────┼───────────┐
  10.68.0.1              │           │
                      node01      node02
                      at home     rented
                      10.68.0.2   10.68.0.3
                      └──── cluster ────┘
```

Chomage combines Talos Linux for the machines, WireGuard for private connections and Kubernetes for running workloads. [Machines and clusters](machines.md) describes the supported hosts and what installation changes.

## Your repository

[Getting started](setup.md) shows how to create a repository with `chomage init`. The CLI writes YAML that you can review and edit directly. Each document describes one **resource**, such as a machine or a DNS record.

[How it works](packages.md) explains how names connect resources. The [resource index](resources/README.md) lists the available types and their fields.

## Your applications

[Applications](applications/README.md) extend the cluster with capabilities you choose. For example, [Edge](applications/edge/README.md) identifies addresses on your machines. [DNS](applications/dns/README.md) can keep a hostname pointed at those addresses as they change.

For a photo library, [Storage](applications/storage/README.md) can provide a persistent directory and [Backup](applications/backup/README.md) can copy it to a separate repository. You supply the photo application itself.

## Keeping everything in sync

[Reconciliation](distributions.md) starts on your computer. An optional operator and Flux can keep applying changes from Git while your computer is offline. You retain control over machine installation and [administrative access](access.md).
