# Remove every running participant

[Design](../../README.md) / [Existing tools](README.md)

An installation can run successfully for years while the only person
able to restore it has lost access. Take away the original computer and
the two machines. Assume the independent repository, retained artifacts,
external accounts and a consistent backup remain available.

```text
   Independent choice of source ----> trusted host and application intent
   Independent account access ------> verified replacement equipment
   Independent backup access -------> isolated copy of team-notes
   Independent secret recovery -----> intended access to that copy
                                                |
                                  read the expected saved note
```

## Ask each existing owner to start again

| Owner | What it must do without its previous memory |
|---|---|
| Host management | Bind new machines to a fresh assignment. Establish which prior targets still exist before changing any external record. |
| Source publisher | Recover the accepted selection, distinguish the replacement target, and avoid treating an empty inventory as permission to prune. |
| Secret owner | Recover the exact necessary material or obtain a valid replacement from its issuer. Verify the recipients again. |
| Data owner | Restore to a new destination. Verify the recovery point, contents and identity before permitting writes. |
| Exposure owners | Route clients only after verifying the intended service, ownership of the name and exclusion of obsolete writers. |

These observations can happen in different orders. An application release
may already exist while the data owner still has no usable copy.
A default “create database if missing” must not silently turn a failed
restore into a successful empty installation.

## A recovery failure that extra controllers cannot fix

The native backup tool retained every database snapshot. Its account key
was itself stored only in the database on the lost machines. The correct
backup exists. No surviving actor can obtain it.

Changing the deployment tool, introducing a recovery mode or recording a
second copy of the snapshot address cannot make the key available. Change
the custody arrangement and repeat the loss.

## Evidence for a decision

Run a restoration with disposable targets and an isolated client. Verify
a known record and its data dependencies. Account for the interval
between the verified point and the failure. Record which independent
accounts, decisions and external service guarantees were necessary.
Repeat without granting the old installation's writers access to the
replacement. Nothing here requires a dedicated recovery runtime.

Use the [same saved note and recovery point](../team.md#use-identical-inputs)
to compare the two arrangements. Verify [a later revocation and an export](../after-loss.md)
that survive independently of the restored database.
