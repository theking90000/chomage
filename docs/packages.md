# Agents and packages

An agent is responsible for a result. A package provides a capability, such as managing private connections or reading encrypted credentials. A [distribution](distributions.md) combines those capabilities.

## Sharing information

Agents can cooperate through a shared collection of resources. Each agent reads the information it needs and makes its own decisions.

```text
             Shared resources
      +---------------------------+
      | Network      Machine      |
      | Members      Enrollment   |
      | Connections  Roles        |
      +---------------------------+
          ^   |             |
          |   v             v
       Network agent   Enrollment agent
                            |
                            v
                          Server
```

The Network agent can work out the connections for every member without signing in to a server. The Enrollment agent needs both that information and permission to manage the machine. Knowing the server's address alone grants no access.

## Combining agents

A group of agents can itself act as one agent. For example, you can think of managing a cluster as one responsibility, then look inside it to see the individual jobs.

```text
       Manage the installation
                  |
        +---------+---------+
        |                   |
   Private network     Cluster setup
                            |
                    +-------+-------+
                    |               |
                Machines       Cluster tools
```

This diagram groups responsibilities. The agents can share information across branches. A machine can depend on its network even though the two belong to different branches.

## Access

Each agent needs permission for its own work. An agent that can read a network description may have no access to the private keys. An agent that can inspect a server may still need your approval to install an operating system.

See [Credential](resources/credentials.chomage.dev/credential.md) and [Identity](resources/credentials.chomage.dev/identity.md) for how access to protected values is supplied.
