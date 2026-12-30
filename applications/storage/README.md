# Storage

The [application guide](../../docs/applications/storage/README.md) covers
installation through a Package. The [LocalStorage reference](../../docs/applications/storage/local-storage.md)
describes the API, worker permissions and recovery procedure.

The controller watches LocalStorage, StoragePool, Node, Job and PV changes.
The same image runs a Linux directory worker. Only the worker gets the
selected host directory. It has no Kubernetes API token or Talos credentials.

Run `go test ./applications/storage/... ./packages/storagepool` to exercise
admission, reconciliation, directory creation and pool withdrawal.
