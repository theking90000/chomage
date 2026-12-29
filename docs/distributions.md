# Distributions

A **distribution** is a selection of Chomage features packaged together for a particular job. Chomage comes with two. You can start with just the one on your computer.

## From your computer

Use **chomage-k8s** to prepare your first server. It can set up a private network, install Talos Linux and bring up a Kubernetes cluster. A **cluster** is a group of machines managed together. It can start with one server.

You describe your setup in text files. Git keeps track of the folder where you store them. That folder is your **repository**. Each saved version is called a **commit**. You choose which version Chomage should use.

Chomage checks your servers against that version, makes the changes it can and stops. When you want to add a machine or change the network, use this distribution again.

## Inside your cluster

You can also ask the first distribution to install **chomage-operator**. This distribution stays in Kubernetes and checks its own installation regularly. It keeps the Chomage resource types available there and looks after [Flux](guides/cluster.md#what-flux-adds), a tool that can deliver applications from Git.

The operator reads what is in Kubernetes. It does not read your laptop's files, install machines or change their private network.

## Can I close my laptop?

Yes. Once setup is complete, the server and its services keep running. The operator is optional.

| What you want to do | What you need |
| --- | --- |
| Add another server or change the network | The distribution on your computer |
| Keep Chomage and Flux installed in Kubernetes | The operator in the cluster |
| Have the cluster follow changes in a Git repository | A separate connection between Flux and that repository |

See [how changes take effect](changes.md) when you edit your setup.
