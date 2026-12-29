# Chomage

Chomage is a multi-agent system that continuously reconciles your infrastructure with the state you describe.

You can treat machines in different places as a single installation. For example, a server at home and a rented server can share a private network and belong to the same cluster.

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
```

The cluster tells you which machines work together. The network tells you how they reach one another. Each has its own description, so a connection to the network can also belong to a machine outside the cluster.

## One description, several agents

A **resource** describes one part of your infrastructure. An **agent** looks after a particular condition. Several agents can use the same resource for different purposes.

For example, you give a server a private address once. The agent responsible for the network uses it to work out how other machines can reach the server. The agent responsible for the server uses that information to configure its connections.

```text
       Your description
              |
              v
       Network members
              |
              v
        Network agent
              |
              v
    Connections for each member
              |
              v
       Enrollment agent <---- Machine and role
              |
              v
        Actual server
```

## Reconciliation

Each agent compares what you want with what it can observe. It corrects differences within its authority and checks the result. This is called **reconciliation**.

```text
    Desired state
          |
          v
        Compare <----- Observe
          |               ^
          +-- differs --> Act
          |
          +-- matches --> Done
```

A server that stops responding may still be configured correctly. If an agent cannot verify its state, it reports what remains uncertain. Other agents can continue work that does not depend on that server.

## Putting the system together

See [Agents and packages](packages.md) for how responsibilities fit together. [Distributions](distributions.md) select which agents work together and which resources they can see.

The [resource API](resources/README.md) describes each part of the system, the choices you can make and how to connect them by name.
