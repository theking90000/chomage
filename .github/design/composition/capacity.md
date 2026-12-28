# What if the correction cannot take effect?

[Design](../README.md) / [Composition](README.md)

A team runs a queue. One participant asks for workers, another allocates
up to a limit. The team would like to finish each minute's jobs by the
end of that minute once capacity allows. It also wants to avoid paying
for unnecessary workers.

```text
     New jobs ----> queue ----> work completed by active workers
                      |                               ^
                      v                               |
                Demand owner                    Capacity owner
                      |                               ^
                      +------- requested workers -----+
```

Ten jobs arrive at the beginning of each minute. Each active worker can
finish four jobs in that minute. Both arrangements start by requesting
three workers. The limit is two for four minutes, then four. The queue
starts empty. Workers are immediately available up to the limit.

## Two local rules

**React to the queue.** If jobs remain at the end of the minute, ask for
one more worker next minute. Otherwise ask for one fewer, down to one.

**Use known demand.** Ten jobs at four per worker need three workers.
Keep asking for three. Report the difference between requested and
active capacity.

```text
                       React to queue         Use known demand
   Minute   Limit      Ask   Active   Left    Ask   Active   Left
      1       2         3       2       2      3       2       2
      4       2         6       2       8      3       2       8
      5       4         7       4       2      3       3       6
      6       4         8       4       0      3       3       4
      8       4         6       4       0      3       3       0
     11       4         3       3       0      3       3       0
     12       4         2       2       2      3       3       0
     13       4         3       3       0      3       3       0
     14       4         2       2       2      3       3       0
```

To reproduce any row, add ten to the previous backlog, subtract four
per active worker, and keep zero if the result would be negative.

## What changes in the design?

The first rule clears the initial backlog two minutes earlier. Then it
repeatedly releases capacity that the workload needs. If the limit had
stayed at two for an hour it would have requested 63 workers for minute
61. Every request after the first left actual capacity unchanged.

The second rule settles under these assumptions. If arrivals double or
worker performance changes, three workers will no longer suffice.

## Try a different interaction

If the demand owner can see the exact unfinished work plus new arrivals
before requesting capacity, it can ask for one worker per four jobs,
rounding up. In minute 5 it sees 18 jobs, requests five workers, gets
four and leaves two jobs. In minute 6 it sees 12 jobs and requests
three. It clears the backlog as quickly as the first rule and then
holds steady. That improvement depends on a timely observation that
the other two rules did not require.

Ask what each participant can observe about **actual** capacity, unmet
demand and the cost of a delayed correction. A stable request can be the
right local answer while customers are still waiting. The backlog and
the limitation must remain visible.

Compare [two switches with separate owners](feedback.md).
