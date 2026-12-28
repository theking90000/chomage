# How much of a promise survives the next handoff?

[Design](../README.md) / [Publication example](inside.md)

A copy is retained for 15 minutes after publication. A reader needs
five minutes of access after receiving an address. The directory plans
to offer the address for six minutes after learning about it.

Six plus five seems to fit. Account for the intervening participants.

```text
     12:00       copy available, retention ends at 12:15
       |    4    notification delay
     12:04       directory learns of the copy
       |    6    time offering the address
     12:10       last offer sent
       |    3    delivery and reuse of that offer
     12:13       last reader obtains the address
       |    5    promised use
     12:18       last reader finishes
```

Assume all intervals are bounded as shown and can occur together. The
participants agree on time. No one renews an old promise by copying it.
The last reader needs three minutes more than the store agreed to provide.

## Change the interaction

If the directory knows only the maximum delay, it can offer the address
for at most three minutes after learning of it. The total is then
`4 + 3 + 3 + 5 = 15` minutes.

If the directory receives a trustworthy absolute end time, it can stop
offering this copy by 12:07. When the notice arrives at 12:01, it can
use the full six minutes. If the notice arrives too late, it cannot make
the offer. In practice, reserve margin for clock uncertainty and any
delay excluded from the example.

A store that can extend the retention guarantee before a new offer
creates another valid arrangement. A reader that can restart the entire
operation might instead accept a shorter usable interval.

## What if nobody knows the last use?

An unrestricted saved link defeats the three-minute bound. A rule for
the publisher's cache cannot bind every reader. Either establish a
different promise for saved links, retain the destination or change
what the reader receives.

[Follow a reader during removal](readers.md) and check what happens
[when the contract itself changes](upgrade.md).
