# The interaction is the design decision

[Design](../README.md) / [Composition](README.md)

Two teams agree to exchange an address. One team means “allocated to a
machine”. The other means “serving this application for this audience”.
Both teams could implement their own promise correctly and still send
traffic to the wrong service.

```text
  What A actually supplies             What B relies on
  --------------------------           --------------------------
  address was allocated       ----?--> current service is reachable
  at some point in time                for these particular clients
```

## Ask the consumer first

What would B do differently after learning this fact? In this example B
would direct new clients to the target. For that effect the answer must
be specific to the intended service, the destination, the observation
point and the interval in which the evidence can be used.

Then ask A which of those facts it can actually establish. If the
address can be reassigned, a stale observation may become dangerous.
Who prevents premature reuse? Who can independently verify that an old
answer is no longer safe?

## Ways to close the gap

| Change | When it could work | What still needs proof |
|---|---|---|
| Use a stronger observation already available from A | A can verify the exact serving condition | B can authenticate and check the observation before acting. |
| Change B to work with weaker evidence | B can independently verify a candidate before publishing it | The probe represents the intended client and does not change customer data. |
| Put the two effects under one owner | The underlying system can couple placement with the name | The whole service exposes a useful and recoverable external promise. |
| Keep the dependency outside | A person or another trusted owner already supplies a stable endpoint | Its availability and cost fit the operator's goal. |

Adding a third agent is justified only when it can make a missing
condition true or establish a fact neither party can otherwise obtain.
Relaying the same insufficient address through another service adds no
evidence.

## An interaction can disappear

If the application is placed behind a stable, independently maintained
endpoint, the name owner need never observe machine placement. This
removes a dependency across that boundary. The owner of the stable
endpoint must still manage the changing backend. Check where the work
went and what fails when that owner is unavailable. Try
[removing one connection](connections.md) without losing necessary evidence.
