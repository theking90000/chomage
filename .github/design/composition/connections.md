# Which connections can disappear?

[Design](../README.md) / [Composition](README.md)

A buyer needs the catalog's current offer. The catalog depends on the
manual and the price list. Does the buyer also need a connection to each
publisher?

```text
     Manual -----+
                 +---> Catalog ----> Buyer
     Prices -----+

     Manual ----?------------------> Buyer
     Prices ----?------------------> Buyer
```

Assume the catalog can actually supply the complete offer and is trusted
to do so. Replace the manual publisher's storage, then move the price
calculation to a different machine. If neither change alters the offer
or the evidence the buyer needs, a direct dependency forces the buyer to
understand a change that should have stayed inside the catalog.

## Find two situations that require different answers

Now the buyer must independently check a quoted price against the
publisher's own terms. A correct catalog and an incorrect one could
produce the same apparent offer from different underlying terms.
The buyer needs another fact.

Can the publisher's authenticated terms accompany the offer? Then the
buyer relies on the publisher's meaning and proof, even if it never
contacts the publisher. If the terms can be revoked immediately and the
buyer needs a current decision, it might need a live check.

```text
     Price publisher -- verifiable terms --> Catalog ----> Buyer
              |                                             |
              +------- current decision, if needed ---------+
```

The first design removes a direct call. It still has a dependency on the
issuer. The second adds availability, access and failure conditions to
every purchase that needs a fresh check.

## Draw what can actually change a decision

Remove a connection and try to construct two worlds that look identical
to the consumer yet require different behavior. If such a pair exists,
expose the missing fact at a suitable boundary, change the responsibility
or decline the promise. If no consumer decision relies on the information,
try leaving the connection out.

An existing channel can carry several meaningful interactions. Conversely,
two participants can share a host and have no reason to exchange any
domain information. Draw each dependency that matters to the outcome,
including shared conditions that could fail together.
