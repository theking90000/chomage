# When preserving the old value is unsafe

[Design](../../README.md) / [Infrastructure example](README.md) / [Access](access.md)

A worker may read `notes/display` until 12:00 UTC. The policy source
becomes unreachable at 11:58. The worker's deployment still exists.
What can the system promise after noon?

```text
     11:55           11:58                 12:00             12:05
        |               |                     |                 |
   right verified   policy unreadable    known expiry     read attempted
```

The unavailable source does not establish that the worker was withdrawn.
The known deadline independently ends this permission. There is no
contradiction between preserving a declaration and refusing its use.

## Compare two enforcement arrangements

**The target enforces the deadline.** Assume it binds the decision to
the intended identity, object and operation, checks the time at use and
covers every relevant path. Missing renewal evidence leaves the old term
unchanged. Check that the target refuses new reads after expiry.

**The target keeps an unrestricted-duration binding.** A separate agent
must remove it. If that agent loses access until 12:05, the binding may
still allow reads at 12:01. A report that says “expired” cannot enforce
the deadline. The arrangement fails a strict noon cutoff unless another
boundary can actually prevent the read.

An already open session or another legitimate source of the same access
may change the answer. State whether the deadline concerns one grant,
all new requests or continued use of previous sessions. Revoking a read
cannot retract material already disclosed.

## What should remain quiet?

Do not create a new right from stale evidence. Do not delete the workload
because its policy source cannot be read. Honor any independently proven
restriction. Verify the actual access as the intended principal, and
identify any remaining exposure and the owner able to address it.

The same distinction applies to an expired certificate, a temporary
network assignment or a bounded data export. The domain determines
what expires and who can enforce that limit.

See [activation delay](activation.md) for a prohibition that becomes
known only after it has already been accepted elsewhere.
