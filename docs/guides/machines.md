# Your server

You can give any physical or virtual machine a name in Chomage. Before you ask Chomage to install an operating system, check whether it supports your machine.

## Can Chomage install Talos on my server?

The current installer starts from **Debian 13 on a KVM virtual machine**. If you rent a server, look for both terms in your provider's description. Debian is the starting operating system. KVM is the technology the provider uses to run your virtual machine.

A spare physical PC running Debian falls outside this installation path.

## What should I check first?

**Installing Talos permanently erases the system disk.** Back up anything you need elsewhere and check that you can restore it. Make sure you can open the server's console through your provider even if the network stops working.

If you are unsure about these details, check with your provider.

| Check | What the installer expects |
| --- | --- |
| Remote login | An SSH key for `root` or for `debian` with passwordless `sudo`. SSH lets Chomage sign in remotely. |
| Disk | One writable disk with a simple Linux system partition and only the necessary boot partitions. Swap must be off. |
| Network | One default IPv4 route and a way to reach the [private network](network.md) after restart. |
| Startup | A 64-bit Intel or AMD machine with BIOS or UEFI, or a 64-bit Arm machine with UEFI. Active Secure Boot or kernel lockdown blocks installation. |

Chomage checks the machine before it decides whether it can proceed.

## What you approve

Chomage first tries to reach Talos over the private network. If the connection times out and you supplied SSH access, it can ask for permission to inspect Debian.

1. **Inspection** lets Chomage sign in and check the machine. Compare the name and address with your provider's records.
2. **Temporary boot** restarts some machines in maintenance mode. This interrupts services and requires a reachable WireGuard endpoint. Other machines skip this step.
3. **Erasure** replaces Debian with Talos. Check the machine identifier, disk name and size before approving.

Before you approve a restart or erasure, compare the SSH fingerprint shown by Chomage with the one from the provider's console. This helps you confirm you have the right machine. Press Enter to decline if anything is uncertain.

## After installation

Chomage checks the machine, disk and settings over the private connection. It can apply supported changes without restarting Talos or asking you to approve another installation.

If a restart leaves the result uncertain, use the provider's console to check which system started before approving anything else.

The current installer targets Talos Linux v1.15.0. It does not automatically upgrade an older installation.

[Machine](../resources/chomage.dev/machine.md) describes the server. [TalosEnrollment](../resources/talos.chomage.dev/talos-enrollment.md) asks Chomage to manage it.
