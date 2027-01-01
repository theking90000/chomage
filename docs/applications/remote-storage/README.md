# Remote Storage

Mount media, archives and other files through [Veloxpack CSI](https://github.com/veloxpack/csi-driver-rclone/tree/v0.5.1).
Applications use ordinary filesystem PVCs. [Compare storage options](../storage/README.md#choose-a-storage-class)
before choosing where to keep application state.

## Installation

```sh
chomage add remote-storage
```

Use the [official repository and chart digest](../README.md#declare-a-package-in-yaml) for the YAML alternative.

```yaml package
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: remote-storage
spec:
  repositoryRef: {name: official}
  chart: remote-storage
  digest: "sha256:<64 hexadecimal characters>"
```

Install once per cluster. The chart includes the controller, both CRDs,
the CSI provisioner and a privileged Linux node plugin. Check FUSE support
on each node, kubelet mount propagation under `/var/lib/kubelet` and network
access to the provider. Remove any competing installation of the same CSI
driver before installing this chart, after migrating its users.

The optional image overrides under `spec.values.csi` are `driver`, `provisioner`, `registrar` and `liveness`. Keep the published versions together for compatibility.

## Connect a remote

1. On first use, select the chart repository and tag. The CLI pins the
   digest in Package/remote-storage. Choose **Configure remote storage now?**
   to include the connection and class in the same commit. Answer no to
   install just the package.
2. Select an existing [RcloneRemote](rclone-remote.md) to skip credential
   setup, or create one named `cloud`.
3. For a new remote, reuse an operator-shared Credential and enter its
   section name, or create Credential/cloud-config from a local
   `rclone.conf`. Keep the file outside Git. **The operator receives the
   entire file**, including other sections. Use a dedicated file if needed.
   Confirm sharing, select `store` from the detected sections and unlock
   your identity to encrypt the file for yourself and the operator.
4. Create [RemoteStorageClass/media](remote-storage-class.md) with base
   path `bucket/media`, policy `Shared` and the default cache mode. You
   can also stop after declaring a new remote and add its class later.
5. Review the declarations together. Confirm once to make one local Git commit.

To add another class, repeat `chomage add remote-storage`. The wizard
skips the installed package. Reuse `cloud` and choose `archives`,
`bucket/archives` and `PerClaim` for separate directories.

## Mount a shared folder

Apply the PVC in the application's namespace. Mount it from multiple Pods
in that namespace. Another namespace can request its own PVC with the same
Shared class to reach the same files. Classes are cluster-wide. Any PVC
using this class can reach that directory.

```yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: movies
spec:
  storageClassName: media
  accessModes: [ReadWriteMany]
  volumeMode: Filesystem
  resources:
    requests:
      storage: 1Ti
```

The requested size participates in binding. Provider quotas still apply.
For a reader, set `readOnly: true` on the Pod's PVC volume and mount.
A bound PVC confirms provisioning. Start a Pod and read a known file to verify credentials and the actual path.

## What readers can observe

ReadWriteMany lets several nodes mount the path. Separate directory caches
can show older listings. With write caching, a closed file can still be
waiting for upload when a node stops. Prefer a single writer per file and
readers that can retry. Avoid databases, shared file locks and workloads
that depend on immediate read-after-write visibility or POSIX semantics.
Keep independent backups of important files.

## Remove

Stop writers, verify uploads at the provider, unmount Pods and remove claims.
Retained PVs keep their Secret references. Keep the remote and Credential
while you need those mounts. Remove class declarations before their remote,
then remove the Package after all mounts are gone. Deleting a class or PVC
does not delete remote files. Clean up retained PVs separately after
recording their paths.
