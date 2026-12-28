# Talos

> **Scope.** This page describes the existing library.
> [Verifying an installation](design/examples/infrastructure/installation.md)
> requires additional evidence from the owner of the actual machine change.

[`packages/talos`](../packages/talos) is a Go library. It is the only
Chomage package that imports the Talos SDK. Its public contract uses native
YAML, standard Go types and two apply modes.

```text
Caller supplies                         Talos library
                                        +-------------------+
Native YAML documents ----------------> | Build, Validate   | --> Native YAML or error
                                        |                   |
Open net.Conn and TLS settings -------> | NewClient         |
                                        |   Version, Apply  | <--> Talos API
                                        |   Close           |
                                        +-------------------+
```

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

The caller owns connectivity, trust, authorization and reconciliation.
An acknowledgement alone cannot establish convergence. After an uncertain
response, observe the target before deciding whether another change is needed.

The library has no CRD, reconciliation loop or persistent state.
