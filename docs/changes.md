# Making changes

Suppose you want to add a second server. You can describe it now and decide later when to install it.

## Give the server a name

Add a [Machine](resources/chomage.dev/machine.md) named `pine` to your setup. Chomage leaves the server untouched. You can add it to your list before you have access to it.

## Give it a place on the network

Give `pine` its own address and key on your [private network](guides/network.md) with a [NetworkMember](resources/networking.chomage.dev/network-member.md). Chomage can now work out how other members should reach it. This change can also add a connection on servers you already manage.

## Give it a job

A [TalosEnrollment](resources/talos.chomage.dev/talos-enrollment.md) connects `pine` to its network address and a role in your cluster. Chomage can now contact it. If the machine needs a new operating system, [review the installation](guides/machines.md#what-you-approve) before allowing it to proceed.

## When does a change take effect?

On your computer, save the change in a Git commit and use that version with [chomage-k8s](distributions.md#from-your-computer). Chomage only reads committed files. A new commit alone does not start a run.

Each time Chomage compares the setup you asked for with what it finds, corrects differences and checks again. This is called **reconciliation**.

| Result | What it means |
| --- | --- |
| Converged | The checks Chomage performed found the requested setup in place. |
| Pending | Chomage has more work it can do now and checks again. |
| Blocked | Something specific is missing or needs a decision. Check the message. |
| Unknown | Chomage lacks enough information to tell. A server may still be restarting. |

If a run stops, changes already made can remain in place. Check the affected server before trying again. A new run checks what is there.

## What if I change my mind?

Removing `pine` from your files does not wipe the server, remove it from the cluster or revoke its access. Returning to an older commit cannot restore a disk. Plan removal and [recovery](guides/access.md) separately, especially when a machine holds cluster data.
