# Move the repository without redeploying the service

[Design](../../README.md) / [Infrastructure example](README.md) / [Git host choice](git-host.md)

An old and a new repository both contain the exact selection `r41`.
A client is reading `notes`. The team wants future decisions accepted
at the new location. Which owners should have to act?

```text
      Earlier                                  Intended

      writer ---> repository A                 writer ---> repository B
                        |                                       |
                    selection                               selection
                        |                                       |
                        +-------- same release and data --------+
```

Matching content makes the ordinary release comparison quiet if the
verified source change preserves its provenance requirements. Matching
bytes alone cannot authorize a different source.

## Decide what is moving

The source assignment owner identifies the replacement independently.
It establishes the permitted writer, accepted history and credentials
for the new origin. The application cannot use a declaration inside an
unverified replacement to appoint that replacement as its own authority.

Keep a single accepted decision about which history governs the target.
An old reader can observe the old repository without remaining able to
publish obsolete requests. Verify the [handover](handover.md) at the
effect where the histories could compete.

## Try interruptions

| Observation | Result required for this move |
|---|---|
| Both origins offer `r41` and the old one is still selected | The replacement can be checked without gaining publication power. |
| A later change exists only at the old origin | Identify the last accepted decision before selecting a successor. Copying an earlier tree cannot establish completeness. |
| The new source is selected but its read fails | Explain the missing access. Preserve independent valid effects. Never turn failure into an empty selection. |
| Both origins accept different edits | Establish which decisions have authority before further dependent writes. A later timestamp cannot resolve conflicting authority. |
| The new reader can publish `r42` | Verify normal adoption, then retire obsolete access within its separate retention and revocation policy. |

The old storage might also contain irreplaceable history, sealed records
or artifact references. Verify their continued availability and the
replacement's independent access before retirement. If the team has to
change the workload's configuration just to move its declaration source,
inspect the [connection that leaked through](../../composition/connections.md).
