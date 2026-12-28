# How an accepted checkout becomes observable intent

[Design](../../README.md) / [Infrastructure example](README.md) / [Git publication](git.md)

The [writer](authoring.md) can disappear once the repository accepts an
edit. A different participant can now maintain what a particular target
sees. It needs read access to that source and permission to publish in
that target. Neither implies the right to push.

## One publisher

```text
     Protected repository selection              Expected target
                 |                                      |
                 v                                      v
     accepted tree at r41 ---> [ Publisher ] ---> owned declarations
                                      ^                   |
                                      +-- compare again --+
```

A publisher can verify one immutable tree, read the selected documents,
discover supported definitions and compare their owned fields with the
target. Its outside promise is observable even if no checkout survives
the process.

An existing trusted checkout can supply the same tree. A publisher using
it needs its selection, integrity and scope established independently.
Reading a working directory while it changes cannot establish that all
documents belong to one revision.

## Would separating retrieval help?

Suppose several independent consumers need the same accepted input and
only one may contact the private source.

```text
  Source reader ----> selected immutable content and provenance
                                      |
                        +-------------+--------------+
                        v                            v
                Declaration publisher       Permitted reviewer
                        |
                   target objects
```

The reader owns the available selection. The publisher owns the target
declarations. The reviewer owns its assessment. Keep the permitted scope
of each reader explicit. Evidence must cover the exact bytes or a binding
to content the consumer can verify and retrieve.

If the participants share Resources, publish the necessary interaction
through that [protected API](resources.md). The existing design still
needs a contract for this exchange before making such a split. A path
to a private working directory or a hidden callback through a parent
would force the consumer to rely on the reader's internals.

## The smallest arrangement to try

Use the single publisher when the only consumer of the checkout is the
one maintaining the selected declarations. Use an existing native
publication contract if it already exposes the right evidence. Introduce
a separate selection owner only for an observable need.

Neither arrangement should infer a complete empty selection from an
unavailable source. A valid partial publication can enable independent
work while [consumers of a whole set](publication.md) still wait.
Check [when a broken document can be isolated](partial.md) before
assuming the unaffected inputs can be identified.
