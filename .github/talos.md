# Talos

[`packages/talos`](../packages/talos) maintains the resource definitions
for Talos identity and configuration. It is the only Chomage package
that imports the Talos SDK.

## Resource definitions

[`talos.New()`](../packages/talos/reconcile.go) maintains two cluster-scoped
definitions through [Resources](../packages/resources/definitions.go).

- [Cluster](cluster.md) identifies a Talos cluster and references its credentials.
- [TalosConfiguration](talos-configuration.md) selects a Cluster and a machine type.

The operator owns the declarations. The reconciler needs only Resources
access. It returns `Pending` after a change and converges when the API
serves both expected definitions. It never decrypts credentials or
contacts a machine. [TalosEnrollment](talos-enrollment.md) maintains its
own definition independently.

## Native configuration and API client

Callers can use the library functions without running the reconciler.

```text
Caller supplies                         Talos library
                                        +-------------------+
Context and TalosConfiguration name --> | Current           | --> Native YAML or error
Native YAML documents ----------------> | Build, Validate   | --> Native YAML or error
                                        |                   |
Open net.Conn and TLS settings -------> | NewClient         |
                                        |   Version, Apply  | <--> Talos API
                                        |   Close           |
                                        +-------------------+
```

[Current](talos-configuration.md#read-a-configuration) reads a configuration
and its Cluster from Resources and resolves the referenced Credentials
with the caller's age identities. Clear the returned bytes after use.

[Build](../packages/talos/config.go) assembles the supplied documents into
one native configuration. Talos rejects conflicting documents. `Validate`
checks YAML locally in metal mode. Both work offline. The caller supplies
all values and keeps sensitive configuration in memory.

[NewClient](../packages/talos/client.go) takes one open connection and a
TLS configuration. The caller chooses how to reach the peer. The first
API call starts TLS over that connection.

```text
Caller                               Talos client
  | ---- net.Conn + TLS settings --> | NewClient
  | ---- Version or Apply ---------> | use the same connection
  | <--- error on connection loss -- |
```

On success the client owns the connection. Call `Close` even if you make
no API calls. If construction fails, the caller retains the connection.
Talos never resolves an address or reconnects. After connection loss,
the caller decides when to open a new connection and create a new client.

Set `tls.Config.ServerName` to the expected certificate name or IP address.
If standard verification is disabled, the caller must supply a
`VerifyConnection` function that authenticates the peer.

`Version` reads the running release tag. `Apply` validates and sends the
exact bytes supplied. Choose `Auto` to let Talos determine whether to reboot,
or `NoReboot` to require a live change. Set `dryRun` to preview the request.

The caller owns connectivity, trust, authorization and host reconciliation.
An acknowledgement alone cannot establish convergence. After an uncertain
response, observe the target before deciding whether another change is needed.
