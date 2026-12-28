# Maintain the identity a client actually sees

[Design](../../README.md) / [Infrastructure example](README.md) / [Service access](service.md)

An application needs an authenticated endpoint for `notes.example.test`.
The selected issuer, challenge owner and endpoint owner can be existing
tools. Assign every write once and check what each observation proves.

```text
  Requested hostname --> Approved issuer --> Certificate material
                               |                     |
                         proof of control       endpoint consumes
                               |                     |
                        Challenge owner        Client handshake
```

## Separate issuance from adoption

A certificate owner maintains the requested names, issuer and renewal
conditions. A challenge owner can establish control of the exact required
name. The endpoint owner mounts or otherwise uses the resulting material.
A client verifies the identity presented on a new connection.

A stored certificate that will remain valid for the required interval
can satisfy the issuance condition. A client seeing an obsolete certificate
still exposes a failure of adoption. Reissuing repeatedly cannot repair a
consumer that never reloads.

## Avoid an impossible dependency

Suppose an endpoint is published only after a successful TLS probe, but
the issuer requires an externally reachable request through the same
unpublished name. Neither loop can enable the other.

Choose an independently available proof of control, or an explicitly
approved path that serves only the required validation request. The
intended application must not become publicly reachable by accident.
Where DNS proof is selected, protect the exact challenge scope separately
from ordinary address records and preserve other active challenges.

## Interruption and time

A renewal can become necessary without a Git edit. Use an independently
usable observation of time and an explicit renewal policy. If time is
uncertain, report why validity cannot be established.

When a response is lost, inspect the selected issuer's outstanding request,
the available certificate and what the endpoint serves. Reuse an existing
valid result. Never submit unlimited replacements to compensate for an
unobserved outcome. Withdrawing one route cannot invalidate a certificate
or validation record another route still needs.

**Open.** For a concrete distribution, name the issuer, the owner of its
bootstrap access, the means of protecting private material and the
observable condition that proves renewal reached every serving endpoint.
