# Definitions and the objects that depend on them

[Design](../../README.md) / [Infrastructure example](README.md) / API evolution

An ordinary application can introduce a kind of object that the API has
never served. Its presence in a chart tells us which definition may be
needed. The owner of that definition remains accountable for every
consumer affected by a change.

```text
  Definition owner --> Served schema <-- Publisher checks the kind
                            |                         |
                            v                         v
                   Existing stored objects     New declarations
                            |                         |
                            +-----------+-------------+
                                        v
                               Compatible reader
```

## One owner per definition

If a selected native installer already maintains the required definition
through its lifetime, give it that effect. If a chart can only create the
initial schema, identify an owner for subsequent drift and evolution.
Two releases requesting the same schema can share a compatible definition.
They cannot independently rewrite it.

A new request for a cluster-wide definition needs authority over its
actual scope. The ability to publish a namespaced application cannot by
itself authorize a change affecting all tenants.

## A change in the same commit

Suppose a revision adds a definition and an instance that uses it.

1. The declaration publisher discovers that the API does not serve the
   required version. It reports the unsatisfied condition and continues
   publishing independent objects.
2. The definition owner observes the schema request through a contract
   already available to it. It compares with the served definition and
   applies an authorized difference.
3. Fresh discovery establishes whether the API actually accepts the kind.
   The publisher can then validate and publish the instance.

These are possible observations in one order. The definition owner can
run first. Its own input cannot depend exclusively on the missing kind.
API rejection is evidence about that write. It never proves an earlier
object was withdrawn.

## Changing a live schema

Preserve a path for every existing reader and writer throughout a change.
For example, a new optional field can be introduced while old instances
remain readable. Verify round trips, stored data, controller compatibility
and any conversion dependency before relying on a new representation.
If an older writer can silently discard the new field, stop the rollout
until it is confined or replaced.

Verify that no surviving object or consumer requires an old version
before withdrawing it. Do not infer this from an empty desired directory
or from one application's removal. The loss of the definition itself
may destroy access to stored data.

An [address with a new lifetime](../../composition/upgrade.md) shows
how a compatible representation can still break an old consumer.

**Open.** For a proposed extension, identify its actual upgrade owner,
the compatibility evidence it can provide and the consequences of
retiring its definition. A distribution can limit automatic admission
to extensions for which these facts are known.
