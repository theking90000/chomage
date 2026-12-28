# Move traffic while preserving a way back

[Design](../../README.md) / [Infrastructure example](README.md) / [Service access](service.md)

The team wants to move `notes` from address `198.51.100.10` to `198.51.100.20`.
A successful DNS update is just one of several conditions. The service
must also preserve the identity of the data being served.

```text
                         +---- old address ----+
  Client -- resolves ----+                     +---> intended dataset
                         +---- new address ----+
```

## Which intermediate states are safe?

| Observed state | Permitted action |
|---|---|
| Old endpoint serves the intended data. New endpoint is absent. | Establish the replacement and its access without disturbing the live path. |
| New endpoint answers with an empty database or wrong certificate. | Withhold traffic. Identify the failed binding. |
| Both paths serve the intended identity and compatible state. | Publish only the changes covered by the approved transition. |
| Provider serves the new address. Some clients still use the old one. | Preserve safe handling of old traffic while evaluating convergence. |
| The prior endpoint can be retired safely. | Verify that no other route depends on it and withdraw only owned effects. |

Maintain these facts independently. A fresh run can resume by observing
which rows still apply. The diagram does not require simultaneous writers
to the data. A service that allows only one writer needs verified exclusion
before moving that responsibility.

## When the simple plan fails

An old backend may be unable to serve compatible requests after a schema
change. A continuing stream of writes may make two independent copies
diverge. If the application provides no safe overlap, require an explicit
interruption policy and a proven transfer of data authority. A reversible
address edit alone cannot undo a write made against the wrong database.

Prevent a released address from silently serving another tenant while
clients still target it. An agent losing permission to inspect the old
endpoint must report that uncertainty before claiming retirement.

## Witness the result

Check provider state, resolution from the intended audiences, a new TLS
connection and a data-level observation. If a recent write is visible on
one path and missing on the other, surface the disagreement. Avoid
declaring success from response codes alone. If both versions use the
same database, even [the expected note](../trial.md#could-the-wrong-participant-have-produced-the-success)
cannot establish which endpoint served a client.

The same [ownership handover](handover.md) applies when the DNS writer
itself changes. Keep that decision independent of the change in destination.
