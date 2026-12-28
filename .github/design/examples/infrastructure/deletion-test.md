# What would break if we removed this component?

[Design](../../README.md) / [Infrastructure example](README.md) / Engineering decisions

Apply this question to every proposed component, including the ones already
in the repository. Begin with the smallest observable example of a failure.
Keep the behavior that remedies it. Reconsider how much of that behavior
requires code owned by Chomage.

```text
  Required condition
           |
           +-- An existing tool owns it? -----> Supply native intent.
           |
           +-- Existing contracts compose? ---> Declare the interaction.
           |
           +-- A representation differs? -----> Translate once at the boundary.
           |
           +-- An effect lacks an owner? -----> Does it need ongoing repair?
           |
           +-- No trustworthy observation? ---> Record the missing proof.
```

These choices can coexist within a single feature. A one-time decision
can need a trusted source and [no ongoing agent](../../composition/necessity.md).
An unobservable outcome remains unverified even when a tool accepted a write.

## Try it on an application

An ordinary chart can already describe a workload. A release controller
can already maintain that chart. A workload controller can already replace
a failed process. Giving Chomage a second writer for any of those effects
would make convergence harder to explain.

Now suppose the application needs a particular credential and only its
encrypted declaration exists. The remaining question is who makes that
exact version available through the interface the application understands.
If a selected external tool already does so under the required limits,
use it. If no owner does, the missing effect is precise enough to design.

## Try it on an exception

Start with the [empty directory after a loss](../../composition/exceptions.md).
A rule framed as a first-run convenience can silently weaken the promise
of an established installation.

A proposed special startup sequence waits for every definition before
letting any declaration reach the API. Remove the sequence. A publisher can
observe which definitions are served, publish supported declarations and
report what remains blocked. The definition owners run independently.
The [two orders](composition.md#try-both-orders) give the same result.

If an ordinary interaction cannot produce a required outcome, show the
counterexample. Identify the unavailable evidence or conflicting owners.
Revisit the decomposition before proposing a change to the shared model.

## Review a candidate

A reviewer should be able to answer these questions in a few sentences.

1. What can an operator verify after this change that was impossible before?
2. Which actor can already cause this effect? What happens to its writes?
3. Which facts cross the boundary, who vouches for each and how do they expire?
4. Which stopped process can be replaced without inheriting its history?
5. Which previously independent work could now be delayed?
6. What remains if this component is removed?

Keep the smallest solution that passes the operator's test and leaves
the ownership of every effect clear.

After a choice has been made, use [one changed observation](drift.md)
to detect an accidental expansion of that contract.
