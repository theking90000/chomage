# A new credential with no interactive step

[Design](../../README.md) / [Infrastructure example](README.md) / Creation

A chart asks for a cookie signing secret for `notes`. This is a different
request from importing a token issued by a DNS provider. Decide which
actor can choose the value before selecting a tool.

| Need | Owner of creation | Evidence required before use |
|---|---|---|
| App-specific random value | One approved producer for this purpose | A durable recoverable selection and known intended consumers |
| Existing external token | Authorized importer | Verified account, purpose, scope and recipient bindings |
| Provider-created identity | Provider-specific owner | Proof of the exact issued identity and its activation state |
| Renewable, short-lived credential | Authorized issuer | Valid lease or equivalent term and a tested renewal path |

## Two attempts see the same missing secret

```text
  Attempt A ---- prospective value A ---+
                                        +---> Conditional publication
  Attempt B ---- prospective value B ---+               |
                                               one selected version
                                                        |
                                       +----------------+-------------+
                                       v                              v
                                  Consumer 1                     Consumer 2
```

For a value that the application can choose freely, identify a single
responsible producer. Concurrent attempts by that owner can still race.
Use a protected, stable purpose and version request. Establish that this
is a new allocation and that the authoritative selection is complete.
Generate only under an approval covering creation and the actual holders.

Seal the candidate in memory. Publish the exact record and selection
conditionally against their expected predecessor. On conflict, read the
winner and verify the binding. Uncommitted candidates must never become
active. On an uncertain reply, resolve the outcome from the durable source.
Consumers wait for the same selected version.

Try [publishing the generated value through a separate Git writer](credential-publication.md)
and verify why the next pull leaves the selection unchanged.

The absence of a runtime Secret is insufficient evidence of a new
allocation. If a surviving database may depend on the old password,
generating a replacement can destroy access to the data.

## When the provider creates the credential

Some providers can activate a credential before its value reaches the
requester. A crash in that interval can leave a live, unrecorded credential.
Use a stable operation reference if the provider can recover the same
result. Otherwise identify the exact provider-side effect, exclude late
publication and establish whether anyone depends on it before replacing
or revoking it. Block the operation when those facts cannot be established.

For a short-lived credential, preserve the ability to obtain a replacement
independently. Persisting an expired value cannot satisfy that requirement.

**Open.** For the first supported producer, demonstrate atomic selection
and recovery across competing attempts. An ordinary Git writer can be the
publisher when its protected edit contract is sufficient. There is no
requirement for a universal password generator or a permanent secret service.
