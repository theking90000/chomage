# A shared API is a managed condition

[Design](../../README.md) / [Infrastructure example](README.md) / Resources

Suppose two agents need to exchange a declaration and a verified fact
without knowing when the other runs. A Resources agent can maintain access
to a shared API for that composition. Another composition can use a
different public contract or an existing service.

```text
  Parent supplies initial access to each participant
                  |
                  v
  +---------------------- Resources API ----------------------+
  |  Definition  <--- the owner of the resource kind          |
  |  Intent      <--- the selected publisher for this scope   |
  |  Observation <--- the owner authorized to attest the fact |
  +----------------------------+------------------------------+
                               |
                           fresh read
                               v
                     Independent consumer
```

## Four different conditions

| Condition | Accountable owner | A real observation |
|---|---|---|
| Participants can reach the expected API | The composition providing access | A permitted request identifies that API and succeeds within its intended scope |
| The API serves a particular kind | Its definition owner | Discovery and validation agree with the intended contract |
| An instance carries current intent | The declaration publisher | Its owned fields match the accepted source and target identity |
| A fact is usable | Its verifier publishes it and the consumer checks its applicability | Source, subject, inputs and lifetime are protected and current for this decision |

The same API can support all four. An API write succeeding proves only
that the API accepted a write. Reading a field named `verified` cannot
establish who wrote it. Ordinary declarations cannot appoint their own
trusted verifier.

See [definitions](definitions.md) for schema changes,
[ownership](ownership.md) for the limits of each writer and
[a reader's decision](observations.md) for the evidence it can trust.

## Where the boundary lies

- A parent may provide the first authenticated connection. Each agent
  obtains its own observations. A parent has no reason to interpret
  the object's domain rules.
- Independent reconcilers sharing Resources exchange domain data through
  the API. Process results explain progress. Avoid passing credentials,
  inventories or decisions between peers through a runner.
- A consumer that reads a declaration and a fact must bind both to the same
  object and relevant inputs. Recreating the same name can invalidate a fact.
- With a shared privileged identity, the participants form a single trust
  boundary. Distinct names in their objects cannot establish independent
  publication rights.

## Reachability has a scope

A temporary API can be reconstructed from authoritative inputs when its
contents are disposable. A target Kubernetes API can also host the shared
resource contract. An agent reaching Resources has gained only that access.
For any other target it must independently establish the destination,
identity and permitted effects. Equating two endpoints because both speak
the same API would grant authority by accident.

A fresh API may be empty while declarations are being replayed. Secrets,
destructive confirmations, ownership records and irreplaceable data need
independent durability wherever their loss would change a decision.
Try [ending a session and losing all temporary state](temporary-api.md).

**Open.** For each deployment, establish which evidence the service actually
protects. If it cannot prove the identity of a writer or [completeness of
publication](publication.md), consumers must withhold effects requiring
that proof. A useful deployment can still support independent work with
a smaller trust requirement.
