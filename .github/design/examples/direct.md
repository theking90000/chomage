# Join two existing tools through one observation

[Design](../README.md) / [Examples](README.md)

Suppose an existing placement tool maintains exactly one active backend
for `notes`. Its native discovery interface can identify that backend,
its readiness and how long the observation is useful. A proxy can consume
that interface directly and maintain a stable client address.

```text
                      reads current eligible backend
   Placement owner <---------------------------------- Proxy
          |                                              ^
          | maintains                                    |
          v                                              |
      Active backend <----- forwards requests -----------+
                                                         |
                                                      Clients
```

The two systems already supply the interactions needed by the reader.
Test them together without inventing a new API, a resource kind or a
common runtime.

## Try a move

| What placement reports | What the proxy may rely on | What a reader should see |
|---|---|---|
| A is ready for this service | A, within the validity of that observation | Its saved note |
| B is allocated while A still serves | Only A is eligible | Its saved note |
| B is ready and the data owner has transferred writes | B can be selected under the transfer contract | The same data through B |
| All observations have expired | No verified backend remains | An explicit service failure rather than an unrelated response |

## A hidden condition

A can be reused by another tenant after placement withdraws it. A proxy
that caches addresses must respect a bound on reuse or independently
authenticate the service before forwarding. If neither condition can be
established, the proposed pairing is unsafe even though both tools meet
their individual specifications.

Test loss of the discovery interface during the move. Decide what maximum
interruption and what stale evidence are acceptable before choosing a
replacement tool. An intermediary that merely copies an address cannot
solve this problem.

The owner of the data still needs its own [recovery contract](existing-service.md#change-the-requirement).
Reachability does not establish that the saved note survived.
