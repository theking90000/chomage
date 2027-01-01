# Reconciliation

A local commit, publication to a remote branch and a change to the running cluster are separate events. The configuration determines which events follow automatically.

## From your computer

`chomage-k8s` reads a selected commit and reconciles the machines, private network and cluster. It also installs [Flux](resources/packages.chomage.dev/package.md#flux), publishes Repository and Package declarations and can start [GitSync](resources/git.chomage.dev/git-sync.md) with its referenced encrypted Credential.

Use this path for initial provisioning and changes to machine enrollment. A local run finishes once its checks settle. It does not continuously watch your branch or submit arbitrary application manifests.

## Inside Kubernetes

The optional `chomage-operator` runs continuously. It maintains Chomage and Flux, provides access to shared credentials and applies declared firewall and storage settings to machines. [GitSync](init-example.md#sync-from-git) gives Flux a branch to follow.

| Change | When it takes effect |
| --- | --- |
| Edit an uncommitted file | Neither the workstation nor Flux sees it yet. |
| Commit a new machine | Run `chomage-k8s` and approve installation. |
| Publish an application declaration on the tracked branch | Flux applies it when the required API is available. |
| A node address changes | Installed Edge and DNS applications can update a record without a commit. |
| Turn off your computer | Running workloads, installed applications and branch synchronization continue in the cluster. |

A successful sync means the declarations were applied. Each resource can still be waiting for its own requirements. Where available, compare `status.observedGeneration` with `metadata.generation` before relying on reported readiness.
