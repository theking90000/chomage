# Backup and Restore progress

The [worker](../applications/backup/worker.go) emits sanitized JSON to
stdout every 10 seconds. Operators can follow the logs and [interpret the result](../docs/applications/backup/README.md#read-the-result)
without enabling controller polling or intermediate status writes. The
controller uses the Job outcome and container termination report to set
final status. A progress reading of 100% can precede verification.

## Future options

Revisit these alternatives if a consumer needs live progress without
following logs. Neither is enabled today.

### Option B — Controller reads worker logs

The controller could fetch a bounded tail of the active worker's logs
through the Kubernetes Pod log API and parse the latest progress event.
This reuses the existing output and works after a controller restart
while the logs remain available. It requires `get` on `pods/log`, which
can expose other workloads' logs in the namespace. Each poll also adds
API server and kubelet traffic. Log rotation or a missing sample can
leave progress unknown.

### Option C — Controller polls a worker HTTP endpoint

The worker could expose its latest sanitized observation at
`GET /progress`. Direct Pod requests avoid the API server for progress
reads. This requires controller-to-Pod reachability, authenticated access,
network restrictions and bounded timeouts. Verify the operation and Pod
identity on each response so a reused Pod IP cannot supply another
operation's progress. Consider this option if log permissions or polling
costs become a concern.

## Shared constraints

Keep workers free of Kubernetes API credentials and the controller as
the sole status writer. If a consumer needs `status.progress`, start with
at most one update every 30 seconds per active operation and skip unchanged
counters. Track sample freshness separately from elapsed time because the
worker may repeat the last observation. Missing or stale progress should
never fail an operation, trigger a retry or delay the final status update.
