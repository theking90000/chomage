# Talos

[`packages/talos`](../packages/talos) is a Go library. It is the only
Chomage package that imports the Talos SDK. Its public contract uses native
YAML, standard Go types and two apply modes.

```text
Caller supplies                         Talos library
                                        +-------------------+
Native YAML documents ----------------> | Build, Validate   | --> Native YAML or error
                                        |                   |
TLS settings and dial(ctx) -----------> | NewClient         |
                                        |   Version, Apply  | <--> Talos API
                                        |   Close           |
                                        +-------------------+
```

[Build](../packages/talos/config.go) assembles the supplied documents into
one native configuration. Talos rejects conflicting documents. `Validate`
checks YAML locally in metal mode. Both work offline. The caller supplies
all values and keeps sensitive configuration in memory.

[NewClient](../packages/talos/client.go) takes a TLS configuration and a
dialer. The caller chooses how to reach the peer. The library never looks
up an address or chooses a route.

```text
Caller                            Talos client
  | <-------- dial(ctx) --------- | first RPC or reconnect
  | --------- net.Conn ---------> | TLS handshake, then gRPC
```

The dialer may hand over an already connected socket once. Each subsequent
call must return a fresh connection or an error. The client owns each
connection it receives. Close the client after use.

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
