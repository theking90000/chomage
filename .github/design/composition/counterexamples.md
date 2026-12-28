# Break the composition before building it

[Design](../README.md) / [Composition](README.md)

Suppose two independently sensible promises exist.

```text
  A keeps the endpoint available if it has a valid certificate.
  B keeps a certificate available if it can reach the endpoint.

        +------------------ needs ------------------+
        |                                           v
     Endpoint                                  Certificate
        ^                                           |
        +------------------ needs ------------------+
```

An already running installation might look perfect for months. A fresh
installation cannot establish either condition. Neither adding a scheduler
nor repeating the same checks creates the missing fact.

Change one interaction. For example, let B verify control through an
independent path. Then try losing that path during renewal. If the
installation still cannot recover under its promised failure model,
the new arrangement also fails.

[Start with only the facts that survive](start.md) to distinguish a
useful feedback loop from an impossible starting condition.

## Other counterexamples

| Looks right when inspected separately | Failure of the whole | What to challenge |
|---|---|---|
| Each agent restores its own preferred replica count | The count alternates forever | Who owns that field, and can another actor express a request without writing it? |
| A reports every change and B consumes only the latest | An intermediate irreversible event is lost | Can the actual outstanding obligation be observed after a restart? |
| A offers a fresh address and B publishes it after a delay | The target has been reassigned by the time clients arrive | Who controls validity, retention and reassignment? |
| A can write only ordinary declarations | A can cause B to exercise a privileged operation | Which owner verifies the real effect and original source? |
| A and B have independent replicas | Both rely on the only copy of one key | Which failure can the composition really survive? |

## Challenge the model too

A repeated action can create new harm even when its surrounding process
is safe to restart. Try [losing an acknowledgment](repetition.md) before
assuming every unfinished request can be repeated.

A single existing service might meet the outcome more simply than any
composition we propose. A one-time human decision might be the only
legitimate source of intent. A static artifact might require no active
owner until it is changed. Do not turn each noun into a permanent agent.

If deleting a diagram, a layer or a piece of terminology changes no
observable decision, the design should be smaller. Apply the same test
to the [concrete examples](../examples/README.md).
