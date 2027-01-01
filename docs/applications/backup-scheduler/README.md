# Backup Scheduler

Schedule recurring filesystem snapshots and see the latest successful backup
even when a later attempt fails.

## Installation

Install [Backup](../backup/README.md), connect a ready BackupRepository
and verify a manual Backup first. For cross-namespace backups, ensure the
installed Backup CRD and controller support `sourceNamespace`.

```sh
chomage add backup-scheduler
```

The command adds the scheduler package to your checkout. Sync the change
and wait for the BackupPolicy CRD. Create a [BackupPolicy](backup-policy.md)
in the namespace where you want to track the Backup requests.

The scheduler watches policies and Backups cluster-wide, updates policy
status and creates and deletes Backups. It needs no Secret, PVC or Job
access. Restrict policy writes to trusted backup operators. A policy can
select any repository and a PVC in any namespace.

## Check a run

```sh
kubectl get backuppolicies -A
kubectl get backups -n backups
```

Check the last success time and the newest history entry. For a stalled
request, inspect the [Backup status](../backup/backup.md#verify-the-snapshot)
named by `status.activeBackup`. A pending request blocks the next run.
If status stays empty, check both CRDs and the scheduler logs.

## Pause or remove

Set `spec.suspend: true` to pause future runs. Wait for any active Backup
to finish before deleting a policy. Kubernetes garbage collection removes
its owned Backup requests and can interrupt an active Job. Snapshots remain
in the repository. To uninstall, remove policies first, then remove the
scheduler Package from your checkout and sync.
