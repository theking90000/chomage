# Backup

See the [operator guide](../../docs/applications/backup/README.md) for the API, permissions and recovery procedure.

## External transfers

Version 0.2.0 lets an external storage driver report Backup and Restore
operations alongside ordinary PVC Jobs. The driver creates a record with
`spec.repository` referencing the existing BackupRepository and
`spec.externalVolume` containing its driver name and opaque volume handle.
A Restore also requires the full snapshot ID. The driver runs the transfer
and writes the status subresource. Restrict create and status update access
to trusted executors in their own namespace. Manually creating a record
does not dispatch a transfer.

PVC requests still use `spec.source` or `spec.destination`. Admission
rejects mixing those fields with an external volume. Only PVC requests
start Jobs. Both types of executor can use the Restic runner, credential
allowlist and redacted reports in this application.

Upgrade the controller and apply both updated CRDs before enabling an
external executor. Helm skips existing CRDs on upgrade. Existing PVC
requests and BackupRepository objects need no edits.

```sh
kubectl apply -f applications/backup/chart/crds/backups.yaml -f applications/backup/chart/crds/restores.yaml
kubectl get backups.backup.chomage.dev,restores.backup.chomage.dev -A
```

## Verification

From the repository root, with Restic 0.18.1 on PATH for the filesystem round trip, run

```sh
go test -count=1 -v ./applications/backup/...
go vet ./applications/backup/...
helm lint applications/backup/chart --strict --set image=backup:test
helm template backup applications/backup/chart --include-crds --set image=backup:test
docker build -t backup:test -f applications/backup/Dockerfile .
```

The Dockerfile also accepts a prebuilt static binary at `<arch>/backup` with
`--build-arg SOURCE=prebuilt`. The same image runs the controller and worker.
The worker emits a bounded JSON report through the container termination
message. Keep raw Restic output out of logs and status.

For a cluster test use a disposable cluster and repository. Follow the
guide with two filesystem claims. Verify restored checksums, a refusal to
restore over existing files, and no new Job after restarting the controller.
Rotate the Credential and verify that the repository check runs again.
Submit a Backup for an unbound PVC. Check for Failed with ClaimNotBound
and confirm that no worker Job or temporary claim appears.
