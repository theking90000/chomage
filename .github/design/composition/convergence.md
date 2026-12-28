# How independent corrections produce a coherent catalog

[Design](../README.md) / [Publication example](inside.md)

The catalog should always show a matching manual and price list. The team
has accepted edition B. Edition A is still permitted until B can replace
it. Each publication already provides a way to retain an edition.

## Give each participant one local decision

```text
               team accepts edition B
                  /        |        \
                 v         |         v
          [ Manual ]       |     [ Prices ]
                 |         |         |
       retained M(B)       |     retained P(B)
                 |         v         |
                 +---> [ Catalog ] <-+
                           |
                      chosen pair ----> reader
```

- **Manual** makes the accepted manual available at its edition address.
  It never needs a price or a list of catalogs.
- **Prices** does the same for the price list, with its own readers and
  access rules. It never needs the manual.
- **Catalog** keeps its current pair until both addresses for the accepted
  edition are verifiably usable by the intended audience. It publishes
  the two references together. A reader uses one pair for a whole lookup.

Nobody starts another participant. The catalog owns only the selection.
An existing publication service can own this decision.

## Why this settles

Keep the choice fixed, both sources accessible and the published copies
valid. Give every participant repeated opportunities to observe and act,
and assume a justified publication eventually succeeds. Model a successful
publication as one step. Read the digits as “manual B available”, “prices
B available”, “catalog selects B”. Start at `000` with A serving.

```text
    Observe in this order       State after each observation
    Manual, Prices, Catalog     000 --> 100 --> 110 --> 111
    Prices, Catalog, Manual     000 --> 010 --> 010 --> 110
    Catalog, Manual, Prices     000 --> 000 --> 100 --> 110
                                                        |
                                     Catalog observes --+--> 111
```

There are six orders of one visit each. Two reach `111`. Four leave both
copies available and the catalog still serving A. The next catalog visit
can switch. After any restart the same rules apply.

Every effective change makes one more condition true without invalidating
another. At most three such changes are possible. A participant may visit
many times between changes. At `111` every decision leaves the state alone.

## What the proof needs

Selecting B requires both retained copies. Starting with a valid pair, no
permitted change produces a mixed edition. That argument still holds if
Prices never returns. Readers keep A, but B will never arrive.

If copies can disappear between observation and use, the retention
assumption fails. If the team can withdraw B before a delayed publication,
the selection needs a check against the current choice. If each publisher
independently replaces its only `latest` address, there is no pair to
select. Revisit [the boundary](cuts.md) for each of those variations.

Try [two overlapping publications](editions.md).
Then [keep changing an unrelated choice](churn.md).
Check [what the whole can report](evidence.md) and compare a
[loop with equally simple local rules that can oscillate](feedback.md).
