# Prove a restore without replacing live data

[Design](../../README.md) / [Infrastructure example](README.md) / [Data and recovery](data.md)

In the [team's test](../team.md#use-identical-inputs), `team-notes` is
lost at 14:00 UTC. A recovery point covers committed
data through 10:30. The team accepts up to six hours of lost changes.
The application records when it acknowledged each saved note.

```text
     10:17          10:30           12:45                   14:00
       |              |               |                       |
   saved N-1042    point P        saved N-1080                loss
       |              |                                       |
       +-- expected --+<--- 3 hours 30 minutes at risk ------>+
```

Assume no later deletion of the test notes. Confirm the application
committed the saves under the consistency rules of this backup. A restored
copy of P must contain both the preexisting `N-1000` and `N-1042`.
It cannot promise `N-1080`. Preserve the test evidence independently
of the lost machines using disposable data.

## Who makes each decision?

```text
   Desired restore of P ----> Restore owner ---> isolated destination D
                                    |                      |
                     provider operation identity           v
                                               application verification
                                                           |
                                     evidence about D at P, no traffic
```

The restore owner may read P and establish D. It has no need to change
the live application, delete its source, contact customers or redirect
traffic. Use a destination that cannot issue real notifications, charge
customers, run live jobs or compete for production writes. Give the
verification client only the required access.

If the restore request times out, identify the provider operation and
destination before considering another attempt. A matching destination
name alone cannot prove that the correct bytes were restored. Preserve a
possible partial copy separately from the verified result.

## Decide whether to use the result

Check lineage, schema, application version and the records the team cares
about. A readable disk can still contain the wrong database. A valid
restore exercise can end here. Its isolated copy has a separate cleanup
policy.

For actual service replacement, establish the latest acceptable point
and an explicit selection of D. Verify exclusion of old writers, establish
the intended application access, check it through an isolated client and
only then allow [traffic](traffic.md). A newer live copy discovered
mid-recovery changes the decision. Reevaluate it before changing access.

Check which [permissions and outside effects](../after-loss.md) changed
since P. The database timestamp cannot establish their current state.

If only the [06:00 point](backup.md#example-policy-for-notes) is usable,
report an eight-hour exposure against the six-hour objective. Preserve it.
The owner of the data decides whether that loss can be accepted.
