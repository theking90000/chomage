# Your server

You can start with a VPS or another machine running Debian, including a server at home. Give it a name you will recognize when Chomage asks you to confirm a change.

## When does Chomage contact my server?

Adding a [Machine](../resources/chomage.dev/machine.md) records its name and any connection details you supply. It leaves the server untouched.

A [TalosEnrollment](../resources/talos.chomage.dev/talos-enrollment.md) tells Chomage which role and [private network](network.md) address to give the machine. Chomage first checks whether it can already reach Talos at that address.

## What you approve

If Chomage needs to inspect the machine over SSH, it asks for permission. An inspection lets Chomage check the machine. You decide separately whether to allow a restart or installation.

**Installing Talos permanently erases the system disk.** Back up your files and check that you can restore them. Before approving, verify the machine's identity and the disk name and size. Press Enter to decline if you are unsure.

## After installation

Chomage checks the machine and its settings over the private connection. It can apply supported changes without restarting Talos or asking you to approve another installation.

If the server stops responding during a restart, check its console to see which system started before approving anything else.
