# Running services

A **cluster** is one or more servers working together. On a single server, the same machine can manage the cluster and run your services.

## What runs on the server?

- **Talos Linux** is the operating system installed on the machine.
- **Kubernetes** runs the services you give it and checks whether they keep running.
- **etcd** stores information Kubernetes needs to manage the cluster. Your family photos still need their own storage and backups.

The part that manages the cluster is called the **control plane**. You can add **workers** to run more services. If your only server fails, there is no second machine to take over.

## What does Chomage set up?

You choose which machines belong together and what role each one plays. Chomage can configure the private connections, bring up the first control plane and check that the parts of Kubernetes it manages are ready.

You can also ask Chomage to install the [operator](../resources/operator.chomage.dev/operator.md). It needs full administrative access to the cluster. Only use an operator image you trust.

## What Flux adds

The operator installs Flux. Flux can take a description of a service from a repository and keep the running service in line with it.

After you install the operator, choose a Git repository, give Flux permission to read it and tell it which files to follow. You can skip this if you prefer to install services yourself.

For example, to host photos, you would supply the photo application's installation files, storage and access settings. Keep a separate [backup](access.md) of the photos.

## Where are these choices recorded?

A [Cluster](../resources/chomage.dev/cluster.md) identifies the group. A [TalosConfiguration](../resources/talos.chomage.dev/talos-configuration.md) describes a role. You can reuse the same worker configuration for several machines. Each machine gets its own [enrollment](../resources/talos.chomage.dev/talos-enrollment.md).
