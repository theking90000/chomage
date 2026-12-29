# Chomage

Chomage lets you manage your infrastructure as a whole. You describe the machines you have, how they should connect and the role of each machine. Chomage checks the actual setup against that description and brings the two into agreement.

## One installation across several locations

You can start with one server at home. If you also rent a server, the two can work together as a **cluster** over a private network.

```text
             Cluster "prod"
      +---------------------------+
      |                           |
      |   node01         node02    |
      |   at home        rented   |
      |      |              |     |
      +------|--------------|-----+
             |              |
      -------+--------------+------
          Private network "prod-net"
             |
        workstation
      Management access
```

Here, `node01` and `node02` belong to the same cluster. Your computer uses a third connection, `workstation`, to manage both servers without joining the cluster.

## Describe shared settings once

Each part of your setup has a name. For example, you can describe the network `prod-net` once and use its name wherever a machine needs to join it. Each machine keeps its own address and key.

Chomage calls these descriptions **resources**. The [resource reference](resources/README.md) shows the choices available for each one.

## Keeping the installation in sync

Chomage is a multi-agent system. Each **agent** looks after one part of your setup. Together they check what is in place, correct differences and verify the result. This ongoing process is called **reconciliation**.

For example, when a new machine joins a private network, existing machines may also need to accept connections from it. Chomage works out which connections need updating from the same network description.

[Agents and packages](packages.md) covers the work you can entrust to Chomage. [Distributions](distributions.md) explains which work you initiate and which runs continuously.

The [Applications guide](applications/README.md) explains how to install and update applications. [Git Editor](applications/git-editor.md) lets cluster components review and publish changes to Git over HTTP.

See the [roadmap](roadmap.md) for planned features and their proposed order.
