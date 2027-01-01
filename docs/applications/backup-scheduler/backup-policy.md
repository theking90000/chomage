# BackupPolicy CRD

After [installation](README.md#installation), declare one namespaced policy
per PVC and repository. This example backs up `photos/library-disk` daily
at 02:00 Paris time. The requests appear in `backups`.

```yaml
apiVersion: backup.chomage.dev/v1
kind: BackupPolicy
metadata:
  name: library-daily
  namespace: backups
spec:
  schedule: "0 2 * * *"
  timeZone: Europe/Paris
  repository: primary
  sourceNamespace: photos
  source: library-disk
  retention:
    daily: 7
    weekly: 4
```

## Spec

| Field | Meaning |
| --- | --- |
| `schedule` | Required five-field cron expression, from minute through day of week. |
| `timeZone` | IANA time zone, default `UTC`. Local times can be skipped or repeated during clock changes. |
| `suspend` | Default `false`. Pause new runs while active work finishes. |
| `historyLimit` | Keep 1–100 completed Backup requests and summaries, default 10. Requests awaiting worker cleanup can remain longer. |
| `repository` | Required cluster-wide BackupRepository name. |
| `source` | Required filesystem PVC name. |
| `sourceNamespace` | PVC namespace, defaults to the policy namespace. |
| `tags`, `exclude`, `excludeIfPresent`, `excludeCaches`, `retention` | Optional [Backup settings](../backup/backup.md#optional-filters-tags-and-retention). |

Only `retention` controls Restic snapshot expiry. Its rules apply across
opted-in snapshots for the same volume in that repository. Limit changes
to `historyLimit` affect Kubernetes records only.

The first cron run is due after creation. Editing the spec starts a fresh schedule
when observed. Resuming skips suspended times. After downtime only the latest
missed occurrence is eligible. A policy skips occurrences while a previous
request is active. Scheduled runs are named by policy UID and UTC minute.

## Run a backup now

Upgrade the [BackupPolicy CRD](../../../applications/backup-scheduler/chart/crds/backuppolicies.yaml)
and scheduler before using this annotation. Helm skips existing CRDs on upgrade.

```sh
kubectl annotate backuppolicy library-daily -n backups \
  backup.chomage.dev/requestedAt="$(date +%s)" --overwrite
kubectl get backups -n backups -w
```

Use a fresh nonempty value for each run. The scheduler records it in
`status.lastHandledRequestAt` when it creates the Backup. Check the result
in `status.history`. Manual runs use the same filters, retention and history
limit as scheduled runs.

While suspended or busy, only the latest request waits. Remove the annotation
to cancel a pending request. If a cron slot and a manual request are due
together, one manual Backup runs. The next cron time stays on schedule.

## Status

`observedGeneration` identifies the evaluated revision. `source` shows the
resolved PVC. `phase` is `Scheduled`, `Running`, `Suspended` or `Invalid`.
For `InvalidSchedule` or `InvalidTimeZone` in `reason`, correct the expression
or zone. `activeBackup` names any outstanding request, even during suspension.

`lastScheduleTime` and `nextScheduleTime` track schedule slots.
`lastSuccessfulTime` records the most recent successful completion.
`history` lists completed requests newest first with their name, scheduled
time, phase and, when available, reason, completion time, duration in seconds,
bytes processed and added, and snapshot ID. Verify a successful snapshot
before [restoring](../backup/restore.md). Retention may have expired older IDs.

[BackupPolicy schema](../../../applications/backup-scheduler/chart/crds/backuppolicies.yaml)
