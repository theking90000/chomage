# Talos

[`packages/talos`](../packages/talos) maintains the resource definitions
for Talos identity and configuration. It is the only Chomage package
that imports the Talos SDK. Talos v1.15.0 requires Go 1.27 or later.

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
                                        +---------------------+
Context and TalosConfiguration name --> | LookupConfiguration | --> Cluster name and role
Context and TalosConfiguration name --> | Current             | --> Native YAML or error
  plus server name and lifetime ------> | ClientTLS           | --> In-memory TLS settings
Native YAML documents ----------------> | Build, Validate     | --> Native YAML or error
                                        |                     |
Open net.Conn and TLS settings -------> | NewClient           |
                                        |   Observe, Apply    | <--> Talos API
                                        |   Close             |
                                        +---------------------+
```

[`LookupConfiguration`](../packages/talos/current.go) reads the declared
cluster name and role without resolving any credentials. Enrollment uses
these fields to classify WireGuard peers for control-plane ingress.

[Current](talos-configuration.md#read-a-configuration) reads a configuration
and its Cluster from Resources and resolves the referenced Credentials
with the caller's age identities. Clear the returned bytes after use.

[ClientTLS](../packages/talos/auth.go) selects the same Cluster and resolves
only its CA Credential. It issues a Talos admin certificate for the requested
lifetime, capped at the CA's expiry. The returned TLS settings trust that
CA and verify the supplied server name or IP. The caller chooses the
lifetime and route. Issuance requires access to the CA signing key and
writes no profile or Credential.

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
  | ---- Version, Observe, Apply --> | use the same connection
  | <--- error on connection loss -- |
```

On success the client owns the connection. Call `Close` even if you make
no API calls. If construction fails, the caller retains the connection.
Talos never resolves an address or reconnects. After connection loss,
the caller decides when to open a new connection and create a new client.

Set `tls.Config.ServerName` to the expected certificate name or IP address.
If standard verification is disabled, the caller must supply a
`VerifyConnection` function that authenticates the peer.

`Version` reads the running release tag.
[Observe](../packages/talos/observe.go) reads hardware, installation,
storage and network state between two boot ID reads. On a running machine
it also reads the active and saved configurations. Clear both `Active`
and `Persistent` after use. Maintenance observations require completed
disk discovery and no existing system disk.

`Apply` validates and sends the
exact bytes supplied. Choose `Auto` to let Talos determine whether to reboot,
or `NoReboot` to require a live change. Set `dryRun` to preview the request.

The caller owns connectivity, trust, authorization and host reconciliation.
An acknowledgement alone cannot establish convergence. After an uncertain
response, observe the target before deciding whether another change is needed.

## Proposed control plane integration

The [extended configuration reader](talos-configuration.md#proposed-configuration-references)
keeps native rendering in Talos. The etcd and Kubernetes packages each
own their definition and a reader for their declared inputs. Keep those
readers independent of the clients that manage running services.

```text
TalosEnrollment
    +-- per machine
    |     +-- talos.Current --> etcd and Kubernetes configuration readers
    |     +-- Talos client ---> Observe, Apply
    +-- per Cluster
          +-- Talos client ---> membership, status, Bootstrap

Admin caller
    +-- Talos client ---------> Kubeconfig
```

Extend `LookupConfiguration` with the etcd and Kubernetes references.
[Enrollment](talos-enrollment.md#kubernetes-api-endpoints) can then
classify peers and compute API endpoints without resolving their secrets.
Keep the Talos SDK here, including reads of membership, outstanding
bootstrap requests, etcd health, KubePrism and static pod status.
[Enrollment](talos-enrollment.md#etcd-bootstrap-and-health) decides when
to call [Bootstrap](https://github.com/siderolabs/talos/blob/v1.15.0/pkg/machinery/client/client.go#L487).
Keep [Kubeconfig](https://github.com/siderolabs/talos/blob/v1.15.0/pkg/machinery/client/client.go#L343)
an explicit read for a caller needing Kubernetes admin access. The caller
supplies those bytes to a Kubernetes client and clears them after use.
Neither `talos.Current` nor `talos.New()` contacts a machine.
