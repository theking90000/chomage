# Chomage as composition

**What can independent systems accomplish together that none of them
can accomplish alone?**

Chomage explores how to operate infrastructure by composing independent
systems. An operator should be able to describe an outcome and rely on
the whole to maintain it. A maintainer should be able to explain and
change one small part at a time.

Start with an empty project. Every line of code, previous decision and
proposed way of dividing the work can be discarded. These pages are
design proposals. Their examples test an argument under stated
assumptions. Actual tools still have to demonstrate the promised behavior.

```text
  From outside, a team can publish an edition under a familiar name.

      team supplies edition --> [ Publication ] --> reader finds edition

  Look inside one possible publication.

      +----------------------- Publication ----------------------+
      |                                                          |
      |   [ Copy store ] --- retained address ---> [ Directory ] |
      |          ^                                      |        |
      |          +---- addresses still promised --------+        |
      |                                                          |
      +----------------------------------------------------------+

  Zoom out. A catalog can use two publications.

      [ Manual publication ] -------+
                                    +---> [ Catalog ] ---> one offer
      [ Price publication  ] -------+
```

The team no longer has to supply an address. The store and directory
must keep each copy available [as long as readers can rely on its address](composition/readers.md).
The catalog introduces another obligation. Can a reader get a price
and a manual for the same edition? Neither publication can establish
that alone.

An **agent** observes its surroundings, acts on a condition it owns and
checks the result. A composition can play that same role in another
arrangement. Drawing a larger box creates no new actor, authority or
ability to observe the world.

Make every interaction explicit. For each connection, show what crosses
it and which decision could change. [Leave unnecessary connections out](composition/connections.md).
Two participants can depend on the same limited supply without ever
needing to communicate with each other.

Give no participant a special place in the design. When a rule seems
to need an [exception](composition/exceptions.md), isolate the missing
condition and try changing the composition.

## Read the argument

[Ask who reconciles the whole](composition/whole.md).
[See why the catalog settles](composition/convergence.md) or
[try removing every agent](composition/necessity.md). Explore
[how to build and challenge a composition](composition/README.md).
Then [compare concrete arrangements](examples/README.md) against the
same operator need.

The [decision to write Chomage-specific software](composition/value.md)
comes last. If removing it leaves the promised behavior intact and the
system equally easy to operate and maintain, leave it out.
