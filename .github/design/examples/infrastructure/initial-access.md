# How does the first agent obtain access?

[Design](../../README.md) / [Infrastructure example](README.md) / [Distributions](distributions.md)

Trace each dependency until it ends in a fact or capability already
available independently. An operator can supply that condition, an
existing service can maintain it, or another agent can make it true.

## Find the loop that cannot start

```text
  Publisher needs to fetch private Git
       |
       v
  Needs the Git reader credential
       |
       v
  Needs the encrypted Key from Resources
       |
       v
  Needs the publisher to fetch private Git
```

Changing invocation order cannot help. Provide a limited, independent
way to read the selected source. A trusted checkout already available to
an operator is another possible input. The publisher still verifies the
source's identity, freshness and scope.

[Work out the smallest surviving inputs](first-pull.md) for a publisher
that also needs an image from a private registry.

## The same test applies everywhere

| Cycle | Independent condition that could break it |
|---|---|
| The API credential is available only through the inaccessible API | An authenticated session supplied by the host |
| The decryption identity is sealed only to itself | An independently available opening capability |
| A private route is needed to configure its first peer | An independently verified provisioning path |
| The owner of a new API requires an instance of that unavailable API to start | An ordinary release request that an existing owner already understands |
| The only backup credential is inside the failed system | A separately preserved means of access to the backup store |

Each example names a property. A trusted session is appropriate only
when its actual permissions and exposure fit the recipient. Protect the
choice of trusted source from the actor it is supposed to constrain.

## What survives a restart?

A parent can maintain the first usable connection or account for a child.
The parent verifies that condition on every fresh observation and releases
only what the child is entitled to use. For an operator-unlocked session,
the expected result after restart might be a clear request for another
unlock. For unattended work, demonstrate how the authorized actor obtains
what it needs without a person.

If the setup that introduced the agent is no longer available, a replacement
must still recognize the right target and its own authority. Retain the
necessary independent evidence. Never treat a missing record as proof
that a new identity should be generated or a new target initialized.

**Review exercise.** Disconnect each source in turn. Write down who can
restore it and what that actor needs. If every answer eventually points
back to the disconnected source, the design still contains an unresolved
dependency.
