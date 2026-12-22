# Editor

The editor lets applications in your cluster read and change individual [resources](../resources/README.md) in Git without giving them credentials for your repository.

You can give an application [permission to edit only the NetworkMember named `laptop`](../resources/permission.md#example), even if several memberships share a YAML file. Run `chomage` to apply the grant.

The application identifies the resource by kind and name. The editor checks with Kubernetes that the application may edit that resource and locates its declaration in your repository.

## Publishing a change

The editor validates the full set of declarations with the proposed changes and returns a preview. Before publishing, it checks access again. If `main` has changed since the preview, the application must request a new one. Otherwise, the editor publishes the reviewed changes in a single commit.

If the application changes the laptop’s address, run `chomage` to update the cluster machines and [export a new configuration](../../infrastructure/networking/README.md#export-a-client-configuration) for the laptop.
