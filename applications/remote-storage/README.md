# Remote Storage

See the [installation guide](../../docs/applications/remote-storage/README.md)
for credentials, claim examples, verification and removal.

The controller owns configuration requests and StorageClasses. The operator
delivers configData, the CSI provisioner owns PVs and the node plugin mounts
filesystems. The controller never writes provider data or handles PVCs.

## Build and verify

Run from the repository root.

```sh
go test ./applications/remote-storage/... ./cmd/chomage
docker build -f applications/remote-storage/Dockerfile -t remote-storage:dev .
helm lint --strict applications/remote-storage/chart
helm template remote-storage applications/remote-storage/chart --include-crds \
  --namespace chomage-system --set image=remote-storage:dev
```

On a disposable cluster, check that two PerClaim PVs have different
`spec.csi.volumeAttributes.remotePath` values containing their PV names.
Check that two Shared PVs have the same path. Mount them on separate nodes,
write a new file, wait for upload and directory refresh and compare bytes.
Remount after rotating the Credential. Verify retention after PVC removal.

## CSI packaging

The chart includes a rendering of the [Veloxpack v0.5.1 chart](https://github.com/veloxpack/csi-driver-rclone/tree/v0.5.1/charts)
under the included Apache license. To refresh, render that checkout with
`helm template remote-storage charts -n chomage-remote-storage --set image.rclone.tag=v0.5.1,controller.logLevel=2,node.logLevel=2,feature.enableFSGroupPolicy=false`.
Keep the release label dynamic, correct the chart version labels, remove
the namespace from CSIDriver, set fsGroupPolicy to None to avoid recursive
ownership changes and pin the images in values.yaml. Keep
`--extra-create-metadata=true` for PerClaim and verify driver substitution
before upgrading. The plugin needs privileged mount propagation.
