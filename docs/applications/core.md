# Core

Core provides the tools to set up and recover your infrastructure and deploy applications from Git.

## [Applications](../resources/core/application.md)

Once you’ve approved a [Registry](../resources/core/registry.md) with `chomage`, you can deploy, update or remove applications from that Registry by pushing changes to `main`.

For example, to change the message served by [`welcome`](../resources/core/application.md#example), edit `spec.values.message` and push the change. Check the [Application’s status](../resources/core/application.md#status) to see whether the update has taken effect.

You can also [update Chomage itself](../cli/update-chomage.md). By default, you run `chomage` to deploy the release you’ve selected in Git.

## Resource definitions

Applications can [extend Chomage with new kinds of resources](../resources/core/application.md#resources-supplied-by-an-application). For example, an HTTP application could let you publish messages by declaring an `HTTPMessage` for each one.

You can commit the Application and its messages together. Removing the Application leaves the resource definition in place.

## Workload access

You can [group Applications together or isolate them](../resources/core/application.md#application-isolation) to control which ones can share credentials and storage.

Each isolated Application can receive its own [permissions](../resources/editor/permission.md) to read or edit resources in Git. Run `chomage` to grant or revoke access.
