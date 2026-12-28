# Know when another observation is useful

[Design](../../README.md) / [Infrastructure example](README.md) / Feedback

A condition can be locally correct while the larger system still needs
work. It can also be incorrect when repeating a pass immediately would
accomplish nothing. These distinctions matter to an operator diagnosing a
quiet system.

```text
  A observes X ---> A changes Y ---> B observes Y
       ^                                  |
       |                                  v
       +----------- B changes X <---------+
```

## Four ways this loop behaves

| Observed behavior | Example | Design response |
|---|---|---|
| Both conditions hold | The definition is served and the instance matches | No writes. Verify quietness on a fresh pass. |
| A change enables new work | The definition just became discoverable | Let affected agents observe again. |
| Nothing inside the loop can enable work | The source is unavailable and both need it | Report the external dependency. Keep other work moving. |
| Every pass creates more work | Two owners set different values for one field | Resolve competing ownership or inconsistent comparisons. |

## Would a stopped agent pass the test?

On a disposable target, observe the same [address set](names.md)
through the provider and the owner. Change one managed value, then
leave it alone. Compare what the target actually received.

```text
       initial match     owned change     fresh match     access lost
           |                  |                 |              |
       no write           repair           no write       no write
       verified           verify again     verified       unknown
```

The last result assumes the owner can no longer read the record.
Only the middle correction shows it can still act. For the matched
cases, an unchanged value alone cannot rule out repeated writes of the
same value. Use the provider's evidence of attempted changes where it
exists. Report the verification limit where it does not.

## An example that never settles

A publisher rewrites a request whenever any field on the object changes.
A consumer writes its observation, including the latest storage revision.
That write changes the revision, making the two observations appear stale
again. Neither intended value has changed.

```text
  observed revision 12 --> write "saw 12" --> revision 13
  observed revision 13 --> write "saw 13" --> revision 14
```

Compare the domain fields each actor owns. Bind evidence to the relevant
identity and inputs. Use storage versions to guard conditional writes.
Exclude incidental bookkeeping from the desired comparison unless the
domain explicitly depends on it. If nothing relevant changed, publish
nothing.

## Several execution strategies can satisfy the same condition

A bounded round can revisit an agent after another agent made progress.
An external controller may observe an event or reevaluate on its own
schedule. A lost event should delay an observation at most. A notification
cannot authorize a write, prove that a dependency is ready or replace a
fresh comparison.

Give time a domain meaning. A certificate renewal date or an overdue
backup can justify fresh work even with unchanged declarations. Updating
a generic `lastChecked` field on every pass prevents quiet convergence.

When reviewing a loop, name the observation that should eventually leave
the state unchanged. If the only answer is that a retry counter expires,
the architecture still owes an explanation.

Different owners writing separate fields can also [keep each other
oscillating](../../composition/feedback.md). Check what happens when
both observe before either acts.

An operator can also [ask what silence proves](silence.md) while the
desired state remains unchanged.

## What should the enclosing system report?

An application can still serve clients while its release publisher has
lost source access. A backup can meet today's recovery objective while
the next copy is blocked. Report both the verified behavior and the
unmet obligation. A supervisor must preserve a child's failure even
when the [outside promise still holds](../../composition/partial.md).

The decision to observe again is separate. A completed change to a
definition may enable another publisher immediately. A provider outage
in the same round does not erase that opportunity. Nor does an immediate
revisit make the outage disappear.
