# When is a published set complete?

[Design](../../README.md) / [Infrastructure example](README.md) / Publication

A reader lists one member in a network. The list is complete as far as
the API is concerned. The intended network may still contain three members.
Removing peers on the strength of this list could sever the only route
back to the machine.

```text
  Accepted source          Publication in progress       Consumer
  ----------------        ------------------------      -----------
  r7  A B C                r7  A B C                     usable at r7
  r8  A C D                r8  A . .   + r7 B C          mixed
  r8  A C D                r8  A C D   + r7 B            still mixed
  r8  A C D                r8  A C D                     verify r8
```

In this example, the live set must exactly match the source. A reader
using a protected, isolated snapshot could instead select a complete
revision without interpreting unrelated objects as members.

## What must be established?

The scope of a decision determines its evidence. Checking one independent
object may require only that object's identity and current value. Choosing
a relay, assigning a unique address or removing obsolete access requires
the entire relevant set.

1. Identify the authoritative source, revision, selected scope and
   publication owner. Pin all source inputs for the comparison, including
   changes to selection rules.
2. Establish the exact expected identities and relevant fields within that
   scope. A count cannot distinguish `A B C` from `A C D`.
3. Compare them with protected, freshly observed API content. Include
   unexpected objects, replacements and objects being deleted. Validate
   the whole set before treating a missing member as withdrawn.
4. Bind the evidence to the same inputs at the point of use. A newer
   revision, a changed source or an intervening write invalidates an
   affected decision. Use conditional writes at the actual target.

## A concrete way to satisfy the contract

A trusted publisher can verify one accepted revision, publish its selected
objects, and make the expected membership and content digests available
through a protected public contract. A reader can compare this inventory
against the facts it actually consumed. A digest covers canonical public
inputs and stable identities. Keep secret plaintext out of the evidence.

For changes requiring current intent, an earlier inventory stops
justifying a change when the authoritative choice moves beyond it.
Establish [when that happens](activation.md). If a consumer cannot
establish that a choice is still valid, withhold changes requiring it.
Protect against an old publisher finishing late. A marker written last
can [select inconsistent inputs](../../composition/editions.md).

This is a proof requirement. A source supporting atomic verified snapshots
could satisfy it differently. No particular inventory resource is required.

## Try to falsify the result

| Intervention | Expected observation |
|---|---|
| Stop after updating A | The consumer cannot use a mixed set to replace routes. |
| Omit D while keeping obsolete B | Matching counts still fail the comparison. |
| Replace C under its old name | Facts bound to the old identity fail. |
| Publish a complete empty revision | Owned removals can be evaluated under [withdrawal rules](withdrawal.md). |
| Start with an empty API and an inaccessible source | Absence remains unknown. |
| Change an unrelated network | A consumer with independent proof for its own network can continue. |

**Open.** Choose how a particular source and API establish a protected,
current, complete set and serialize conflicting publishers. A read followed
by an unrelated external write cannot guarantee atomicity across systems.
For an effect that cannot tolerate that gap, require enforcement at the
target or withhold the write.

Compare [three possible sources of complete membership](membership.md).
