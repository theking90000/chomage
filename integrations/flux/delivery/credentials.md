# Credential consumer contract

A [Key](../../../docs/resources/core/key.md#delivery-to-an-application) can request delivery to a single isolated Application. Only the CLI has both an unlocked master and authority to deliver. Each new projection or activation requires an administrator at the terminal. The operator, runtime account and Helm installer have neither a decryption identity for these Keys nor access to the projected Secret.

## Package requirements

Declare the consumer in the pinned chart's metadata. Substitute an actual image digest for the placeholder.

```yaml
annotations:
  chomage.dev/credential-image: registry.example.org/product/consumer@sha256:<digest>
```

Bootstrap authenticates the Helm configuration using the OCI manifest digest and the approved Registry. It verifies the current Application UID, release spec including values and post-renderers, digest, Helm readiness, runtime account and any [upstream definitions](upstream.md). The image needs to be pullable by the nodes without a namespace pull Secret. Approving its digest delegates execution of that image with the plaintext. Review its provenance, network behavior and logging independently.

The executable must support this fixed contract.

- Use the image entrypoint and arguments. Run as UID and GID 65532 with a read-only root filesystem, no Linux capabilities and the runtime's default seccomp profile.
- Read binary bytes from `/var/run/chomage/credential`. There is no Kubernetes API token, user-supplied configuration, environment override, init container or sidecar. The Pod uses the namespace's default account without automounting. This contract does not support a writer that also needs Kubernetes source access.
- Implement `/chomage-ready <revision>` in the same container. Exit successfully only after the running process has consumed the mounted credential for this Pod. The argument is a SHA-256 digest of the encrypted file. The CLI independently verifies the binding and Secret data. File existence alone is insufficient. Report no credential data in logs, termination messages, events, probes or diagnostic output. Readiness relies on the approved executable and kubelet. Verify external effects separately.

## Authority and interruption

Bootstrap retains a restricted namespace named `chomage-key-<hash>` for each Key. It checks namespace ownership and the complete Pod, Secret and RoleBinding inventories. No workload installer gets a grant here. A local RoleBinding may reference only a Role limited to reading Pods. Treat all such readers as observers of status, metadata and termination messages. Keep all broader cluster grants, administrator identities, schedulers, nodes, API storage and backups, audit sinks and webhooks with access to Secret requests inside the trust boundary. Configure encryption at rest for Kubernetes Secrets independently of Git encryption.

[Admission](../resources/credential.go) restricts Pod and Secret creation to the Talos bootstrap admin, rejects Pod connection and container injection requests, and permits only gate removal on a protected Pod. Bootstrap checks policy ownership and probes admission with empty dry runs before disclosure. The [scheduling gate](https://kubernetes.io/docs/concepts/scheduling-eviction/pod-scheduling-readiness/) holds the Pod until the CLI compares its admitted spec with the approved request. A changed image, extra mount or argument prevents activation. The conditional gate patch tests UID and resource version. The policy compares old and new containers and volumes. Standard scheduling and kubelet status updates remain available.

[Reconciliation](credential_delivery.go) derives the immutable Secret name from the full binding. It compares current Git, Application and namespace evidence before each change. The same approved Pod can restart its container. A missing Pod requires another approved bootstrap pass. A superseded package or Application UID triggers a guarded stop even when a replacement is waiting for its dependencies. A switch between Key names checks for consumers across namespaces. A revision change under the same name can stage the new Secret before shutdown. Bootstrap waits for observed absence before starting a replacement, and checks acknowledgement before retiring obsolete projections. Removal uses UID and resource-version preconditions and retains the namespace. Unknown ownership, a partial list or an unconfirmed write requires inspection and a fresh comparison.

Restrict concurrent administration. Git and Kubernetes do not offer a shared transaction. A credential already held by a process, retained in a backup or copied elsewhere must be revoked at its source. A [forced deletion](https://kubernetes.io/docs/concepts/workloads/pods/pod-termination/#forced-pod-termination) or lost cluster cannot fence a node. Stop the old writer independently before authorizing recovery.

## Integration checks

Use a nonproduction credential and a compatible test image on an authorized instance.

1. Inspect the proposal and reject it once. Confirm no Secret or consumer was created. Approve the exact binding and verify the admitted Pod, scheduling gate removal, file permissions and readiness.
2. With the installer and sibling identities, verify denial of Secret reads, Pod creation, exec and ephemeral containers. Check that the Pod-only observer can see the binding and Ready condition without Secret access.
3. Interrupt after projection and before activation. Rerun with the original checkout and then a replacement workstation. Verify another prompt, no competing Pod and no writes on a converged pass.
4. Rotate, hold readiness false and verify retention. Confirm readiness, run bootstrap again and verify removal. Repeat with a different Key name and a recreated Application. Confirm the new UID needs approval.
5. Withdraw, verify Pod termination before Secret removal and check that the namespace remains. Revoke the test credential at the provider.
