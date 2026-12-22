# Editor

The editor lets applications in your cluster read and change individual [resources](../resources/README.md) in Git without giving them credentials for your repository.

An application identifies a resource by API group, kind and name. The editor locates each declaration in the repository and checks with Kubernetes that the application has permission to perform the requested operation.

For example, you can give an application [permission to edit only the NetworkMember named `laptop`](../resources/editor/permission.md#example), even if several memberships share a YAML file.

## Publishing a change

The editor validates the full set of declarations with the proposed changes and returns a preview. If `main` has changed since the preview, the application must request a new one.

Before publishing the reviewed changes in a single commit, the editor checks the application’s permissions again.

## [Permissions](../resources/editor/permission.md)

The Permission controller checks whether the grant in Kubernetes matches the editor access declared in the Permission. Only the CLI can grant or revoke access.
