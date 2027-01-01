# Backup Scheduler

See the [installation guide](../../docs/applications/backup-scheduler/README.md).
The controller watches policies and Backups across namespaces. A policy owns
its immutable Backup requests. The Backup controller owns execution.

From the repository root, run

```sh
go test ./applications/backup-scheduler/... ./cmd/chomage
go vet ./applications/backup-scheduler/...
helm lint applications/backup-scheduler/chart --strict --set image=backup-scheduler:test
helm template smoke applications/backup-scheduler/chart --include-crds --set image=backup-scheduler:test
docker build -t backup-scheduler:test -f applications/backup-scheduler/Dockerfile .
```

For a smoke test with Backup installed, use a disposable PVC and repository.
Schedule every minute, check that only one Backup runs, suspend the policy
and verify the active request finishes. Resume and check the next occurrence.
