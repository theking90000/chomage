# Talos

[`packages/talos`](../packages/talos) is a Go library. It is the only
Chomage package that imports the Talos SDK. Its public contract uses native
YAML, standard Go types and two apply modes.

```text
Caller supplies                         Talos library
                                        +-------------------+
Native YAML documents ----------------> | Build, Validate   | --> Native YAML or error
                                        |                   |
Endpoint, TLS settings and dialer ----> | NewClient         |
                                        |   Version, Apply  | <--> Talos API
                                        |   Close           |
                                        +-------------------+
```

[Build](../packages/talos/config.go) assembles the supplied documents into
one native configuration. Talos rejects conflicting documents. `Validate`
checks YAML locally in metal mode. Both work offline. The caller supplies
all values and keeps sensitive configuration in memory.

[NewClient](../packages/talos/client.go) uses one IP endpoint and the supplied
transport. The first call connects. `Version` reads the running release tag.
`Apply` validates and sends the exact bytes supplied. Choose `Auto` to let
Talos determine whether to reboot, or `NoReboot` to require a live change.
Set `dryRun` to preview the request. Close the client after use.

The caller owns connectivity, trust, authorization and reconciliation.
An acknowledgement alone cannot establish convergence. After an uncertain
response, observe the target before deciding whether another change is needed.

The library has no CRD, reconciliation loop or persistent state.
