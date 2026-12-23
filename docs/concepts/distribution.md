# The Chomage distribution

A Chomage distribution is a curated collection of applications that work together to help you set up and manage your infrastructure. Each distribution brings together compatible versions of the applications so you don’t have to choose them individually.

## Required applications

Every Chomage distribution needs both of these applications.

- [Core](../applications/core.md) provides the tools to establish trust, set up and recover your infrastructure, and deploy the applications you declare in Git.
- [Networking](../applications/networking.md) connects your machines and devices over WireGuard so you can reach and manage your cluster.

## Optional applications

The official Chomage distribution also includes the editor and updater.

- The [editor](../applications/editor.md) lets applications read and change specific resources in Git with your permission.
- The [updater](../applications/updater.md) checks for new releases that match your update policies. If you enable automatic updates, it uses the editor to commit those changes to Git.

Without these applications, you can still edit your configuration and select new releases yourself in Git.

## Independently installed applications

Publishing an official chart makes it available for you to choose. Only components selected by your distribution install with the platform. You can deploy independent applications from any [Registry](../resources/core/registry.md) you’ve approved. Declare each [Application](../resources/core/application.md) in Git and choose its release independently of the Chomage distribution.
