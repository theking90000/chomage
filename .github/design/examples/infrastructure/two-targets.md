# One agent can observe two systems

[Design](../../README.md) / [Infrastructure example](README.md) / [Distributions](distributions.md)

An existing management environment contains a declaration for an external
service. That service cannot yet pull its own declarations. Which limited
condition would let it operate independently?

```text
  Resources A                                    Target B
  +-----------------+                          +--------------------+
  | Desired reader  | ----> Assigned owner --> | Reader assignment  |
  | Source binding  |             ^            | Limited API access |
  | Target identity |             |            | Running publisher  |
  +-----------------+             +-- observe -+--------------------+

  Approved Git source -----------------------> B can now pull directly
```

The example owner maintains a working publisher assignment in B. It
needs initial access to A, independently verified credentials for B and
a precise description of the source and scope B may read. It can be a
composition of existing deployment and access owners. If B can already
pull the intended history, the missing effect may not exist at all.

## Define the boundary before copying anything

| Item | Proposed owner |
|---|---|
| Intended placement and scope of B's publisher | Authorized source in A |
| B's serving identity | Verified against an independent target assignment |
| The publisher workload and its limited access | Selected owners in B or an explicitly authorized writer acting on B |
| Selection of application revisions | Their accepted Git history |
| Observed state of a release | Release owner in B |
| Permission to change A's authority | Remains outside B's assignment |

Specify an owner for each destination field. If A maintains the publisher
workload, B cannot also overwrite that workload from its own pull. The
content B publishes must exclude any field already owned through A.
For a planned transfer, use [one-writer handover](handover.md).

## One-way trust can be intentional

A status observation from B may explain that a reader is missing.
That observation cannot choose a replacement recipient or approve a
broader credential. A compromised destination must not be able to ask
the source for arbitrary secrets under the guise of recovery.

A generic two-way copy would let an observation in B rewrite intent in A,
and could turn a temporary deletion in B into a permanent withdrawal.
If a fact must travel in the reverse direction, name the fact, its
verifier and consumer, the scope it covers and when the evidence expires.

**Open.** For any proposed bridge, point to the exact condition that fails
without it. A relationship between two compositions alone needs no new
controller.
