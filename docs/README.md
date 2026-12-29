# Chomage

Chomage helps you manage the servers you use for self-hosting. You describe the setup you want. Chomage checks what is already there, makes the changes it can and tells you what still needs your attention.

## Suppose you want to host your photos

You have a laptop and a rented server. You want your family to reach the photo library even when your laptop is off.

You can use Chomage from your laptop to prepare the server. It can install **Talos Linux**, the server's operating system, and set up **Kubernetes**, which runs the services you install. Chomage uses a private, encrypted connection to manage the server.

You choose the photo service, install it, decide who can reach it and arrange backups. Once the service is running, you can close your laptop.

## How do I describe my setup?

Give each part a name. You might call your server `cedar` and your network `home`. Then you can say that `cedar` should join `home`. If you add another server, you can refer to the same network by name.

Chomage calls each description a **resource**. The [resource API](resources/README.md) shows how to write them and which choices are available.

## Where do I start?

- [Compare the distributions](distributions.md) to see what runs on your computer and what runs on the server.
- [Check your machine](guides/machines.md) before you install anything. Installing Talos erases the system disk.
- [See what changes](changes.md) when you add a second server.
