# Resources

Resources is designed to make the Kubernetes resource API available locally
so independent reconcilers can share declarations and observations without
running a Kubernetes cluster. Each module will publish its own resource
definitions as standard CRDs. Reconcilers will use ordinary Kubernetes
clients to read and update the in-memory inventory. The inventory can
disappear when the process exits.

The package currently includes the reconciliation logic and a native entry
point. The executable waits for reconciliation requests from the native host
and reports `Blocked` on each pass. Probing and starting the API server are
deferred.

Build the executable from the repository root.

```sh
go build -o resources ./packages/resources/cmd/resources
```
