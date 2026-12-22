# Declare a resource

Run `chomage create <kind>` from the root of your instance repository on `main`. Push any previous commits first.

The CLI asks for the details of the [resource](../resources/README.md), checks the declarations together and shows you the Git diff. **The diff includes your local YAML edits.** Leave them all unstaged or stage them all.

If you approve, the CLI commits the changes together and pushes to `main`. If you decline, your own edits stay in place.

## Declare your first control plane

After [selecting a Chomage release](init.md#choose-a-chomage-release), run these commands in order. Review each change before publishing it.

| Command | What to enter |
| --- | --- |
| `chomage create machine` | Name the [Machine](../resources/core/machine.md#example) `beacon` and enter its Debian SSH address. |
| `chomage create network` | Create [`backbone`](../resources/networking/network.md#example). The CLI selects the first Network as the cluster’s management network. |
| `chomage create networkmember` | Connect `beacon` to `backbone`. Give it a private address and a reachable WireGuard endpoint. The CLI creates the [NetworkMember](../resources/networking/network-member.md#example) and its encrypted Key together. |
| `chomage create clustermember` | Choose `beacon` and the `controlplane` role for the [ClusterMember](../resources/core/cluster-member.md#example). |

Review the [installation requirements](install.md#before-you-start), then [check the plan](plan.md) before installing Talos.

You can [add a worker](install.md#add-a-worker) later using the same management network.

## Other resources

| Task | Command |
| --- | --- |
| [Let a network member reach a cluster API](../resources/networking/cluster-access.md) | `chomage create clusteraccess` |
| [Grant access to Kubernetes resources](../resources/core/kubernetes-access.md) | `chomage create kubernetesaccess` |
| [Add a source of OCI packages](../resources/core/registry.md) | `chomage create registry` |
| [Import an Application’s resource definitions](../resources/core/application-api.md) | `chomage create application-api` |
| [Choose which application updates to follow](../resources/updater/update-policy.md) | `chomage create updatepolicy` |

You can write any resource directly in YAML. To deploy [`welcome`](../resources/core/application.md#example), save its declaration in a `.yaml` file, [validate it](validate.md), then commit and push it to `main`. With an approved Registry and an existing workload group, that’s all you need to do.
