# Can we replace a part without redesigning the whole?

[Design](../README.md) / [Composition](README.md)

A boundary is useful if it permits independent change. Test it by replacing
one participant with something that has a different internal structure.

```text
        What the outside relies on
        ------------------------------------------
        A published name reaches the chosen service

        Arrangement one          Arrangement two
        +------------------+     +------------------+
        | Placement        |     | Existing service |
        | Serving evidence |     | with a stable    |
        | Name updates     |     | endpoint         |
        +------------------+     +------------------+
```

The second arrangement may need less code. It may also place more trust
in a provider, expose a different failure domain or make restoration more
difficult. Replacing a part is an experiment against the outside promise.

## A replacement that looks compatible

Both implementations return the same address for the same name. The
first retains a previous target until clients have moved. The second
releases it immediately. Clients with a cached answer can now reach a
different tenant. Successful lookups in steady state concealed a material
difference during withdrawal.

The consumer can narrow the required promise if the audience is entirely
under its control. Otherwise the replacement needs a stronger guarantee
or a different arrangement.

## Test in both directions

- Keep the consumer unchanged. Replace the producer. Can it still
  establish a fresh, trustworthy fact and understand failure?
- Keep the producer unchanged. Replace the consumer. Can it still bound
  the effects of the new consumer's actions?
- Restart the whole arrangement. Can an observer distinguish an existing
  match from a different owner using the same name?

A boundary that requires every consumer to know the producer's internal
history has failed this test. Move the decision back to the owner that
understands it, or expose the missing fact explicitly.

## Try removing the boundary itself

There is a cost to each interaction. If both sides have to change
together, trust the same actor and share one inseparable effect, try
keeping the work together. If one side can be replaced, restricted or
reused independently, the split may be worth maintaining.

Now [upgrade the contract itself](upgrade.md) and account for promises
that outlive the participants.
