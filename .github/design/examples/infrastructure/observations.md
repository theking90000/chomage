# Can the consumer trust an observation?

[Design](../../README.md) / [Infrastructure example](README.md) / [Resources](resources.md)

A reader finds a record saying that the endpoint for `notes` is ready.
It is about to direct new clients there. Which change to the reader's
evidence would make that decision wrong?

```text
     Requested endpoint                 Actual serving endpoint
             |                                    |
         publisher                         authorized observer
             |                                    |
             v                                    v
       desired fields                     observed serving fact
             |                                    |
             +------------> reader <--------------+
```

## Change one fact at a time

| Alteration | What the reader needs to distinguish |
|---|---|
| The publisher also writes the observation | Is this actor independently trusted to establish both facts? |
| The endpoint is replaced under the same name | Does the evidence still refer to this actual target? |
| The request changes its destination | Which decision inputs were checked? |
| The observer checked from a different network | Does that result cover the audience the reader will direct? |
| The observer is gone and the record remains | Is the observation still valid for this decision? |
| The record is recopied into a second API | Can the reader verify the original source or a trusted new observation? |

A protected status field can be useful. Its name alone cannot establish
a trusted writer, and limiting who can write it does not ensure the
writer checked the right thing.

## Avoid an unnecessary evidence protocol

If the reader can directly verify the required behavior in its own
environment, try that. A domain calculation might also be reproducible
from authoritative inputs, as with a [computed peer view](topology.md).
A report that merely repeats the same calculation may be optional.

When another participant alone can establish a necessary fact, agree
on the narrowest observation it can actually stand behind. Include the
subject, relevant inputs, verification scope and usable lifetime when
those distinctions matter. If the participants share Resources, protect
that publication and its authorship there.

A parent that only knows a child exited successfully cannot supply
the missing domain observation. A previous report may remain useful
for diagnosis after it has ceased to justify a new change.
