# What changes when two systems become one?

[Design](../README.md) / [Composition](README.md)

A reader asks for the team's manual by a familiar name. The team wants
each new selection to become available and permits the previous complete
edition during the change. A copy service keeps an edition available at
an address. A directory keeps a name pointed at a supplied address.
On their own both services need someone to connect them.

```text
  Team supplies edition ------> [ Copy service ] ----> Usable address

  Team supplies address ------> [ Directory    ] ----> Usable name
```

Connect them by making a verified address produced by the first system
available to the second. Assume for the moment that the copy stays
available through the last permitted use of every returned address.

```text
                 +-------------------- Publication ---------------------+
  Edition ------>| [ Copy service ] -- usable address --> [ Directory ] |
                 +------------------------------------------------------+
                                              |
                           Reader can find the edition by name
```

What changed outside? The team no longer supplies the address.
What changed inside? Someone must ensure that an address means the
same thing on both sides. Who can choose the edition, who can write
the directory, and how long a copy is retained still matter.

## Does a promise travel back?

In the [opening example](../README.md), the directory can establish a
hold on the copy before it offers the address. It keeps the hold until
the last promised use has ended. The copy service enforces retention.

```text
       Copy service -------- usable address -------> Directory
             ^                                           |
             +------- holds for promised uses -----------+
```

Another store might retain every copy for a guaranteed interval. A
directory that can [fit the entire use inside that interval](time.md)
can use the first, simpler drawing. The need to preserve the copy stays.
The reverse interaction can disappear.

## Open another box

Perhaps the copy service itself consists of a copier and a verifier.
The copier can promise that the bytes were sent. The verifier can
establish that a reader received the intended edition.

```text
  Edition ---> [ Copier ] ---> Candidate copy
                                    |
                   +----------------+
                   v
             [ Verifier ] ---> Evidence for this edition and address
```

The directory needs the verified result. It has no reason to know whether
copying took one attempt or five. If the verifier can no longer read the
copy, a previous success cannot justify directing new readers there past
its useful lifetime.

## Close the box and use it again

The team also publishes a price list. A catalog can depend on the
outcomes of two independent publications.

```text
     [ Manual publication ] -------+
                                   +--> [ Catalog ] --> One coherent offer
     [ Price publication  ] -------+
```

Suppose the catalog must never show a price for a different edition.
Two working publications alone cannot promise that. A reader needs
a common edition reference, or the two documents must be published as
one unit. Split by the behavior that must hold together.

This is why composition is more than grouping participants. It can remove
a burden from the outside, introduce an obligation inside, and reveal a
condition that no participant previously owned.

[Derive the catalog's behavior](convergence.md),
[try changing the boundary](cuts.md) or
[follow a reader during replacement](readers.md).
