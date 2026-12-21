# Chomage dashboard chart

Version 2 replaces the original Git credential mounts with the [editor API](../../editor/README.md). Remove the old binding, Git and scratch settings. See the [current example](../examples/README.md).

The chart renders a Deployment and an ingress-denying NetworkPolicy. Use an isolated Application. Chomage assigns the runtime account for its live UID. The chart disables automatic token mounting and projects separate short-lived API and editor tokens. Its Kubernetes API token reads the public editor CA and can surface optional observations with existing read access. The chart creates no Secrets, accounts or access grants.

The dashboard listens on loopback. Grant port-forward access only to trusted administrators because all users of the console exercise the same runtime identity.

```sh
chomage kubectl -n chomage-app-console port-forward --address 127.0.0.1 deployment/console 8080:8080
```

Open http://127.0.0.1:8080/ and stop the tunnel when finished. Editing defaults to disabled. The editor enforces all grants independently of the UI.
