# Remote Storage

Mount media, archives and other files through [Veloxpack CSI](https://github.com/veloxpack/csi-driver-rclone/tree/v0.5.1).
Applications use ordinary filesystem PVCs. [Compare storage options](../storage/README.md#choose-a-storage-class)
before choosing where to keep application state.

## Install

Install once per cluster. The chart includes the controller, both CRDs,
the CSI provisioner and a privileged Linux node plugin. Check FUSE support
on each node, kubelet mount propagation under `/var/lib/kubelet` and network
access to the provider. Remove any competing installation of the same CSI
driver before installing this chart, after migrating its users.

From your infrastructure checkout, run each command and review its local
commit. Select the chart repository and tag when prompted. The CLI pins the
chart digest in Package/remote-storage.

```sh
chomage add remote-storage
chomage credential add
chomage storage remote add
chomage storage remote-class add
chomage doctor
```

1. Encrypt a native rclone configuration file outside Git as Credential/cloud-config.
   Share it with the cluster operator. Skip this step if you already have one.
2. Connect [RcloneRemote/cloud](rclone-remote.md) to the section named
   `store` and Credential/cloud-config.
3. Choose `cloud`, class name `media`, base path `bucket/media` and policy
   `Shared`. Repeat the class command for `archives`, `bucket/archives` and
   `PerClaim`. See [RemoteStorageClass](remote-storage-class.md).

Review the commits and push your branch to Flux. Check the installation.

```sh
kubectl -n chomage-remote-storage rollout status deployment/csi-rclone-controller
kubectl -n chomage-remote-storage rollout status daemonset/csi-rclone-node
kubectl wait --for=condition=Ready rcloneremote/cloud remotestorageclass/media
kubectl get storageclass media -o yaml
```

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
A bound PVC confirms provisioning. Start a Pod and read a known file to
verify credentials and the actual path. Check `kubectl describe pod` for
mount failures and the node plugin logs on the affected node.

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
