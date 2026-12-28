# Can the first report ever appear?

[Design](../../README.md) / [Infrastructure example](README.md) / [An unfamiliar API](new-api.md)

The extension is already approved within its assigned scope. Suppose its
definition and release can each be requested through an existing interface.
The installation starts with no report API, workload or corresponding
rights. No outside participant will intervene.

## Try changing only the interaction rules

```text
     release selected -----> verified assignment ----+
                                                     v
     kind served --------------------------------> right
            |                                        |
            v                                        v
     report request -----------------------------> worker ----> report
```

The picture shows a possible arrangement. Vary when an independently
trusted verifier can establish the assignment, and when the worker is
permitted to start.

| Verifier can use | Worker may start before the read is granted | Worker cannot start until the read is granted |
|---|---|---|
| Protected release assignment | Can start | Can start |
| Independently observed running process | Can start without access and wait | Stuck |

The bottom-right cell is a cycle. The verifier needs a running process.
The process needs a right. The right needs the verifier. **Changing
execution order cannot supply any of them.**

In the other cells the worker can produce a report only after the actual
right exists. A worker that starts early must be able to wait without
exercising unapproved access or reporting false readiness.

## Reproduce the result on paper

Mark each condition as soon as its stated prerequisites hold. Revisit
conditions in any order until no new mark is possible. Assume all
permitted operations eventually succeed and the facts remain true.

```text
   Kind served          independent definition request
   Release selected     independent release request
   Report requested     kind served
   Assignment verified  release selected OR running process, per row
   Read permitted       assignment verified AND kind served
   Process running      release selected, plus read if required by column
   Report observable    report requested AND read permitted AND running
```

The alternatives on the assignment line represent different verifier
contracts. A deployment cannot fall back to weaker evidence to escape
the cycle.

## Introduce a second cycle

Require the publisher to hold **every** request until every kind in the
commit is served. Both opening requests now depend on the missing report
kind. All four cells stall before the kind is served.

A narrower publication boundary can let compatible, independently
justified work proceed. The original [complete-set obligation](publication.md)
still applies wherever several objects have to agree. Removing that
obligation just to make publication faster would change the design.

This exercise tests whether a first result is reachable under the stated
rules. It leaves the verifier's trustworthiness and the authority behind
the requested read to the [access design](access.md).
