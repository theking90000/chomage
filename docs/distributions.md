# Distributions

A distribution brings together a set of agents and gives them an environment in which to work. The same packages can be used in different distributions.

Chomage includes two distributions. Each has its own source of information and its own responsibilities.

## From your computer

**chomage-k8s** can prepare and maintain an installation starting with existing machines. It reads a saved version of your descriptions from a local Git repository. Git lets you keep the history of those descriptions.

```text
    Local Git repository
             |
             v
       chomage-k8s
             |
             +--> Private connections
             +--> Talos machines
             +--> Kubernetes cluster
             +--> Optional operator
```

This distribution checks the selected setup, makes the changes it can and stops. You choose when to use it again.

## Inside Kubernetes

**chomage-operator** runs continuously in a cluster. It reads resources from Kubernetes and maintains its own installation, the Chomage resource definitions and [Flux](resources/operator.chomage.dev/operator.md#flux).

```text
      Kubernetes API
          |      ^
          v      |
     chomage-operator
          |
          +--> Operator installation
          +--> Resource definitions
          +--> Flux
```

## Using both

An [Operator](resources/operator.chomage.dev/operator.md) resource describes the distribution you want in the cluster. Both distributions understand it.

```text
      chomage-k8s
           |
           | installs
           v
    +-----------------------+
    | Kubernetes cluster    |
    |                       |
    |  Operator resource    |
    |          |            |
    |          v            |
    |  chomage-operator     |
    +-----------------------+
```

Installing the operator delegates the work shown inside the cluster. Machine enrollment and private network configuration remain with **chomage-k8s**.
