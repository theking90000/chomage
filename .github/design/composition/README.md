# Build a whole from independent behavior

[Design](../README.md) / Composition

Imagine a reader who always uses the same name to reach a service. The
machine serving it can disappear. The reader wants the same service to
be reachable again without learning a new address.

What would have to remain true? First ask someone outside the system to
demonstrate the result.

```text
  Before a move       reader -- same name --> intended service on A
  After a move        reader -- same name --> intended service on B
```

The reader can check the identity and content of the answer. They care
about the interruption they experienced. They have no reason to specify
how many processes maintain the behavior.

## Find a composition

One existing system keeps the service running somewhere and exposes its
current address. Another maintains the association between a name and a
chosen address. Neither promise alone satisfies the reader.

```text
  Before connecting the systems

  Placement needs capacity             Naming needs a destination
      |                                     |
      v                                     v
  Serving location                     Resolvable name

  Connect the matching conditions

             +-----------------------------------------------+
  Capacity ->| Placement ---- current location ----> Naming  |-> Stable name
             +-----------------------------------------------+
                                    |
                       Who can see a stale location?
```

The composition supplies one of its own prerequisites internally.
Naming no longer needs a person to enter a destination on every move.
The operator still owes capacity, an accepted service selection and the
means to maintain the name. The reader still needs to reach the result.

## Check the connection

Placement might expose the assigned address before the service is ready.
Naming might need an address that already serves the correct content.
Similar field names hid a gap. Publishing faster would make it worse.

A solution might already exist. Placement may expose a verified serving
endpoint which Naming can use directly. Another arrangement might keep
a stable front door and change its backend. Both can satisfy the reader.
If a single managed service already does so under the required conditions,
try removing both proposed parts.

## Look inside, then zoom out

Placement may itself compose a scheduler, a process supervisor and a
readiness check. Naming may be an independent service. Each can change
internally as long as its observable behavior still satisfies the other.
A third system can now rely on the whole to send a request by name.
Try [losing the serving machine](whole.md) and identify who actually
restores access.

## Follow the publication example

See [how two systems become one](inside.md), then
[why the catalog settles](convergence.md). Try publishing
[two editions at once](editions.md). One late write can leave a
correct announcement pointing at the wrong documents.

## Explore a question

| What are you trying to understand? | Try this |
|---|---|
| What does Chomage contribute? | [Remove a manual intervention](value.md) |
| Does anything need to run? | [Take every agent away](necessity.md) or [try one instruction](control.md) |
| Is this participant really special? | [Try the first-run rule after a loss](exceptions.md) |
| Can the participants work together? | [Compare what one supplies with what another needs](boundary.md) |
| Should two participants even interact? | [Remove a connection and try to make the answer wrong](connections.md) |
| Can two changes proceed separately? | [Mix one old choice with one new one](independence.md) |
| Can unrelated activity prevent progress? | [Change the color faster than a manual can be copied](churn.md) |
| Who should make a shared decision? | [Put it in different places](cuts.md) and [regroup the participants](regroup.md) |
| Does a shared outcome need one writer? | [Let two teams retain the same copy](shared.md) |
| Can we reuse a guarantee? | [Offer one spare machine to two services](reserve.md) |
| What does the operator still owe? | [Turn off the editor's computer](environment.md) and [start after a loss](start.md) |
| Can the previous answer be retired? | [Follow an outstanding reader](readers.md) and [try every ordering](interleavings.md) |
| How long can another system rely on an answer? | [Spend a 15-minute guarantee across several participants](time.md) |
| Did the work happen before the interruption? | [Lose the answer to an irreversible request](repetition.md) |
| Can two workers use one permission? | [Try moving the record of use](claim.md) |
| Why do independent corrections keep repeating? | [Give two sites a switch each](feedback.md) or [limit the available capacity](capacity.md) |
| Can we trust the overall result? | [Compare two successful checks](evidence.md) and [try to break the promise](counterexamples.md) |
| Can we continue despite a failure? | [Separate a usable path from a spare path](partial.md) |
| Will a change stay small? | [Replace a participant](substitution.md) and [count the decisions that must change together](maintenance.md) |
| Can old and new participants coexist? | [Change the meaning of an address](upgrade.md) |
