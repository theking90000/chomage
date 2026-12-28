# Direct recipients or a custodian?

[Design](../../README.md) / [Infrastructure example](README.md) / Choosing a secret path

Start with the exact secret, the holders that may have it, and the
consequence of losing each holder. Choose the simplest path which preserves
both recovery and the intended restrictions.

```text
  Direct opening                         Mediated release

  Encrypted version                      Protected source
       |                                        |
       |                                  Custodian checks
       |                                  current requester
       v                                        |
  Approved consumer <--- its key                v
       |                                  Approved consumer
       v                                        |
  Provider operation                      Provider operation
```

## Four installations of the same DNS agent

| Environment | Where the first authority comes from | Behavior after a restart |
|---|---|---|
| Trusted operator session | An independent unlock under the operator's control | A new session may require another unlock. |
| Isolated long-lived worker | Its own protected recipient key and approved sealed versions | Resolve the selected version without the original workstation. |
| Worker with an external store such as Vault | A workload identity recognized by that store and a restricted policy | Authenticate again and request only the approved credential. |
| Worker with a dedicated custodian | An authenticated recipient assignment and the custodian's separately established opening capability | Establish a fresh delivery bound to that recipient and session. |

A cluster can host any arrangement it can support. A workstation can also
run a restricted worker. A workload identity usable at one API does not
automatically open an encrypted record.

## Recommended starting choices

For independently recoverable material, retain encrypted versions under a
trusted source and a separately protected recovery capability. Add an
approved workload recipient when its independent key can be established
and its long-term access is acceptable. One holder that can open many
unrelated secrets becomes a trust dependency for all of them.

Where an external store already maintains the required policy, a native
provider integration may be smaller. Verify its bootstrap, availability,
version selection and actual revocation behavior. A short-lived session
with the store does not shorten the lifetime of a static token it reveals.
A recoverable credential must have an independent recovery path if losing
that store is part of the failure model.

## What would justify a Delivery resource?

Consider a consumer with an ephemeral identity, no long-lived decryption
capability and a requirement for a new decision at each disclosure. If no
existing provider can meet that need, two independent agents may need an
authenticated exchange through Resources. Bind the release to the exact
request, recipient, public key, version and lifetime. Establish provenance
of both sides before disclosure.

The [earlier Delivery proposal](../../../credentials.md#deliver-to-a-running-process)
explores that option. The baseline uses no native delivery exchange. The
cost of one includes independent authentication, a sensitive online holder,
failure recovery and ongoing availability.
