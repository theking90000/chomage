# Where application requirements come from

[Design](../../README.md) / [Infrastructure example](README.md) / [Applications](applications.md)

A chart can name a Secret without saying who may create it. A service can
listen on a port without deciding which domain should expose it. Treat the
remaining choices as explicit inputs to the owners capable of satisfying
them.

## Work backwards from the consumer

```text
  Consumer expects                 Selected owner supplies
  ----------------                 -----------------------
  database address <-------------- database endpoint
  Secret name and entry <--------- credential binding
  writable directory <------------ storage claim and mount
  inbound hostname <-------------- route, certificate and DNS
  API read <---------------------- scoped workload assignment
```

A requirement becomes actionable when it identifies a consumer, the
condition it needs, the allowed scope and the observation that counts as
fulfilled. The owner of the input decides how to maintain it. The consumer
verifies the behavior it depends on.

## Three forms of declaration

| Form | Who owns the desired fields? | When it is enough |
|---|---|---|
| Native manifests in Git | The authorized publisher | The application already accepts every needed binding. |
| An editor produces a set of declarations in one commit | The accepted source remains authoritative | A reusable authoring tool can express all choices up front. |
| A declared requirement is continuously translated into another resource | The translating agent owns the derived fields | The answer depends on changing observations, such as a service's current address. |

Choose a single form per effect. Generated and hand-edited intent for
the same field need an explicit ownership transfer.

## Bound the effects of each requirement

For `notes`, the chart's input is a Secret name. A trusted binding couples
that name to one database, one credential version, an intended namespace
and the workloads allowed to see it. Someone allowed to set a display name
cannot thereby select a different Secret or namespace.

An unrecognized requirement remains visible to the operator. Do not infer
a database from a string called `password`, grant every permission
mentioned in chart output or guess whether a volume is disposable.

## Test for missing prerequisites

Draw the dependency in both directions. The consumer must be able to
publish or expose its need before receiving the input. The producer
must be able to observe that need independently of the consumer becoming
ready. If the only producer runs inside the application that needs the
secret to start, the cycle has no first input.

See [credential creation](credential-creation.md) for competing producers
and [extensions](extensions.md) for applications that also publish new APIs.
