# Backup

See the [operator guide](../../docs/applications/backup/README.md) for the API, permissions and recovery procedure.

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
Submit two successive Backups for a disposable, unclaimed PV with `Retain`.
Check that the temporary claim disappears and the PV becomes available
again after both successful and failed Jobs.
