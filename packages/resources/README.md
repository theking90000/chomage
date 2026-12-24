# Resources

Independent reconcilers share declarations and observations through a local
Kubernetes API. Each module publishes its own CRDs. Clients use `client-go`
to access the inventory. Conversion webhooks are unsupported.

The upstream Kubernetes API extensions server runs locally with Kine
providing in-memory storage. It requires no cluster or external etcd.

## Build

From the repository root with Go 1.26.5 or later, run

```sh
go build -o resources ./packages/resources/cmd/resources
```

## Run with the native host

The native host passes `-kubeconfig <path>` and sends reconciliation requests.
Choose a new, unused file path in an existing private directory for each
process. Running the binary alone leaves it waiting for a request.

The first reconciliation starts the HTTPS server on loopback and writes a
private kubeconfig. Once the server is ready, that pass returns `Pending`.
Subsequent healthy passes return `Converged`.

**Anyone with the kubeconfig has full access to the local inventory.**
The inventory disappears when the process exits. The host must then
delete the session’s kubeconfig.
