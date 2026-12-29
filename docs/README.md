# Chomage

Chomage lets you manage your infrastructure as a whole. You describe the machines you have, how they should connect and the role of each machine. Chomage checks the actual setup against that description and brings the two into agreement.

## One installation across several locations

You can start with one server at home. If you also rent a server, the two can work together as a **cluster** over a private network.

```text
             Cluster "grove"
      +---------------------------+
      |                           |
      |    cedar          pine    |
      |   at home        rented   |
      |      |              |     |
      +------|--------------|-----+
             |              |
      -------+--------------+------
          Private network "home"
             |
           desk
      Management access
```

Here, `cedar` and `pine` belong to the same cluster. Your computer uses a third connection, `desk`, to manage both servers without joining the cluster.

## Describe shared settings once

Each part of your setup has a name. For example, you can describe the network `home` once and use its name wherever a machine needs to join it. Each machine keeps its own address and key.

Chomage calls these descriptions **resources**. The [resource reference](resources/README.md) shows the choices available for each one.

## Keeping the installation in sync

Chomage is a multi-agent system. Each **agent** looks after one part of your setup. Together they check what is in place, correct differences and verify the result. This ongoing process is called **reconciliation**.

For example, when a new machine joins a private network, existing machines may also need to accept connections from it. Chomage works out which connections need updating from the same network description.

[Agents and packages](packages.md) covers the work you can entrust to Chomage. [Distributions](distributions.md) explains which work you initiate and which runs continuously.
