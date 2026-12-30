# Distributions

A distribution combines Chomage packages for a particular job. Use **chomage-k8s** to manage your infrastructure from your computer. You can also install **chomage-operator** to take care of Chomage and Flux inside a Kubernetes cluster.

## Prepare a repository

Use the standalone [chomage CLI](setup.md) to create one cluster repository and add machines with interactive prompts. Each confirmed operation creates a local Git commit.

## From your computer

With **chomage-k8s**, you can start with existing machines and a description of your setup. You can prepare the first server, connect machines across sites and bring them together in a cluster.

```text
           chomage-k8s
                |
     +----------+----------+
     |          |          |
  Machines   Network    Cluster
```

This distribution reads a saved version of your setup from a local Git repository. You choose the version and when to apply it. Chomage checks the installation, makes the changes it can and reports anything that still needs attention.

## Inside Kubernetes

The [Package](resources/packages.chomage.dev/package.md) resource lets you choose which build of **chomage-operator** to install. It runs continuously and maintains its own installation, the resource types Chomage uses in Kubernetes and [Flux](resources/packages.chomage.dev/package.md#flux).

```text
       Kubernetes cluster
    +------------------------+
    |    chomage-operator    |
    |       |                |
    |       +-- Chomage      |
    |       +-- Flux         |
    +------------------------+
```

A [GitSync](resources/git.chomage.dev/git-sync.md) tells Flux to follow a branch and apply the repository root.

**chomage-operator** expands each [FirewallPolicy](resources/networking.chomage.dev/firewall-policy.md) into one rule per selected node. Only **chomage-operator** reconciles [FirewallRule](resources/networking.chomage.dev/firewall-rule.md) resources. It uses the Talos API to allow traffic on individual machines. **chomage-k8s** maintains the rules required for cluster access during enrollment. If the operator stops, Talos keeps the rules already applied.

The operator also reconciles [StoragePool](resources/storage.chomage.dev/storage-pool.md) mounts. Firewall and storage changes share the `chomage-talos` Lease in `chomage-system` so only one operator updates Talos configuration at a time. The workstation distribution registers the StoragePool definition locally and leaves mounting to the operator.

The leader watches FirewallPolicy, FirewallRule and StoragePool changes, Machine creation and deletion, and changes to node and pod membership, labels and addresses. It also checks every 30 seconds to detect changes outside Kubernetes, such as a disconnected disk.

When upgrading from a version that uses a different Lease name, stop all old operator replicas before starting the new version. Otherwise both versions can update Talos configuration concurrently.

## Using both

For example, you might delegate maintenance of Flux to the operator while keeping control of machine installations. When you need another server, use **chomage-k8s** to enroll it. The operator continues to look after its part of the cluster.
