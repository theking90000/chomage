# What time is it after a restore?

[Design](../README.md) / [Same team, same loss](team.md)

Recover the database from 10:30. The source and external issuers survived
the loss. Keep their clocks running. The team must be able to read a
saved note without reactivating old permissions or repeating completed
work.

```text
     UTC      Team database         Desired release      Outside the backup

     10:17    N-1042 saved          r41
     10:30    point P taken         r41
     12:02                          r42 accepted
     12:45    N-1080 saved
     13:00                                               report exported
     13:20                                               old access revoked
     14:00    database lost

     Restart  P available           r42 still selected   both effects remain
```

Assume a report was exported to a separate durable store and the revoked
access belonged to a former team member. Neither change is rolled back
by restoring the database. Test a service that can run background work
as soon as it starts.

## Four decisions that cannot use one timestamp

| Question | Required evidence at restart |
|---|---|
| Which notes can the team expect? | The verified contents and effective time of P. `N-1000` and `N-1042` must be present. Later changes are at risk. |
| Which release can read them? | Current selection plus evidence of compatibility with P. A newer release might require a migration. |
| Who may see them now? | Current independently enforced access. An old membership inside P must not restore revoked access. |
| Which reports are still owed? | The report owner's current obligations and evidence of the export. An old local queue can show work that has already finished. |

## An unsafe success

A replacement starts version `1.4.1`, reads `N-1042` and responds through
the public name. It also trusts a restored membership and sends the same
report a second time. The note check passes. The restoration fails.

## Try changing the boundary

If an independent access owner can enforce current membership, a
replacement can expose the permitted reads once that restriction is
verified. If a separate worker owns reports, it can remain stopped until
the export is reconciled. The same application instance may combine all
of these effects. In that case the team needs a genuine isolated mode or
must delay starting it on the live path.

A recoverable dataset can be older than the surrounding world. Identify
who can safely join each recovered fact to a current fact. A single
instruction to “restore everything to 10:30” cannot apply to the account
issuer and the already completed export. [Losing the reply](../composition/repetition.md)
to that export can leave a separate unresolved obligation.

[Compare the proposals](native/comparison.md) using the same outside
observations. The [infrastructure trial](infrastructure/restore.md)
describes the isolated data check.
