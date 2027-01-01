# Portable Storage

See the [operator guide](../../docs/applications/portable-storage/README.md)
for CLI installation, scheduling, backup and recovery. The scheduler,
controller and CSI node service share this executable.

The controller serves Pod admission over HTTPS on port 8443. Helm pins the
Service certificate in the webhook configuration and mounts the Secret only
on the driver container. The certificate lasts ten years. Upgrade the chart
during its final year to renew it. The server reloads the projected key pair
on each new TLS connection. Disabling `namespaceRouting` removes the webhook,
Service and Secret.

## Verification

From the repository root, with Restic 0.18.1 on PATH, run

```sh
go test -count=1 ./applications/portable-storage ./cmd/chomage
go vet ./applications/portable-storage ./cmd/chomage
helm lint applications/portable-storage/chart --strict --set image=portable:test
helm template portable-storage applications/portable-storage/chart --include-crds --set image=portable:test
```

On a disposable two-node cluster with the class installed, run
`applications/portable-storage/smoke.sh portable-ssd node-a node-b`.
It verifies automatic scheduler selection, co-location, a conflicting consumer waiting before Pod binding,
clean relocation, retained PV identity, restored bytes and final detachment.
The test leaves the claim and backups for inspection. Separately test
node isolation under both policies on expendable data before rollout.
