# Can an agent commit a generated secret without looping?

[Design](../../README.md) / [Infrastructure example](README.md) / [Creation](credential-creation.md)

Try the stricter requirement that the selected cookie secret can be
recovered from the private repository plus independent opening material.
The application writer may request a new secret. A separate producer can
choose the value. The source reader has no permission to push.

```text
     Writer commits request for the first cookie key
                            |
                            v
     Accepted source ----> reader ---> target declaration
            ^                                |
            |                       authorized producer
            |                                |
            +---- bounded edit <------ sealed candidate
```

## Why another pull does not generate another value

The stable request is for one specific version of one purpose, such as
`notes-cookie-1`. The producer's desired condition is a valid, recoverable
selection for that request. It has no reason to replace the value when
an unrelated release changes or its own publication comes back through
the reader.

The publication decision must verify the live request and predecessor,
the permitted producer and the exact change. The producer can propose
one new sealed value. It cannot change its own authority, recipients
or the workload. As it sees the newly generated value, the producer is
itself a trusted holder.

The producer can itself hold the restricted edit authority. If a separate
writer shares Resources with it, the two need a protected publication
request there, including the sealed candidate and its binding. That
exchange remains to be designed for a concrete installation.

## Change the source during publication

| What happens first? | What a fresh observation permits |
|---|---|
| A different candidate for this request wins | Verify the existing selection. Never activate the losing candidate. |
| An unrelated edit is accepted | Reassess the effective request under the new revision. Publish only if the original purpose and limits still hold. |
| The request is withdrawn | Reject the late edit against the superseded choice. Do not materialize the candidate. |
| Publication succeeds but its reply is lost | Discover the accepted version. Another pull can supply it to the authorized consumer. |
| A runtime copy disappears later | Recover the selected version. Runtime absence grants no right to replace it. |

An edit that changes the chosen recipient or expected purpose needs
a new decision. An encrypted payload by itself cannot tell an ordinary
Git writer which recipients it was prepared for. The arrangement needs a
trusted sealing path and a recovery check for the exact selection.

## Remove the write path if possible

If the operator accepts an external custodian as the durable owner, the
repository can hold a versioned request and binding. Recover the credential
through that custodian's approved mechanism. This can eliminate the
producer's repository edit. It changes [what can be recovered from the
checkout](repository-boundary.md).
