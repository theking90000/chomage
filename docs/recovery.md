# Recover an instance

Clone a trusted copy of the private instance and install the [bootstrap prerequisites](../infrastructure/bootstrap/installation/README.md). Access to the Git provider and other external services remains independent.

```sh
cd workshop
chomage --validate
chomage recovery check
chomage --plan
chomage
chomage kubectl get nodes
chomage talosctl --nodes 10.68.0.1 version
```

The first two checks work offline before and after release selection. If the plan requests `Application/chomage`, run `chomage create registry` and keep the selected Registry to [choose a release](gitops.md#registry). An existing pin remains valid during a registry outage. Restore registry access before attempting installation.

Use the control plane's private IP. Each command accepts the master password from a private terminal, `CHOMAGE_PASSPHRASE` or `CHOMAGE_PASSPHRASE_FD` pointing to an inherited descriptor. Use one method at a time. Never place the password in Git.

The [Key documents](resources/key.md) recover SSH and WireGuard identities and the Talos and Kubernetes signers. Bootstrap issues temporary clients for the declared endpoint. Nothing has to be restored under the workstation's home directory.

With multiple control planes, bootstrap and `chomage kubectl` check `/readyz` over the declared WireGuard paths when opening a Kubernetes connection. They verify the cluster CA and the shared `kubernetes.default.svc` certificate name while dialing only private IPs. The first ready API server can serve the connection even when the preferred gateway is offline. Each endpoint gets one more readiness check after a transient failure, within an eight-second total budget. If all checks fail, inspect the reported endpoint failures before retrying. If a connection breaks during a write, read back the affected object before retrying. The transport never replays requests.

Talos gateway selection requires an authenticated version read. If a gateway fails, a new `chomage talosctl` invocation can select another reachable control plane. If all paths fail, check the endpoints, UDP forwarding and recovery peer configuration before drawing conclusions about machine state.

Bootstrap seeds `Secret/chomage-operator-age` in the sync namespace. It contains only the operator identity. Protect access to that namespace and its backups. Compromise of this identity also exposes historical ciphertext addressed to it.

Git recovers declared infrastructure and credentials. Application data, provider access, persistent volumes and backups remain separate. During recovery, bootstrap derives [workload namespaces](resources/application.md#workload-identity) from Applications and rebuilds their installer grants. Check target namespaces, private image pull credentials and data restoration before resuming stateful workloads. Review [version 7 migration](gitops.md#platform-updates) before changing an existing release. Earlier lab formats require a fresh instance. Preserve any previous repository needed to administer existing machines.

## Replace a failed control plane

With one control plane offline, run `chomage --plan`. A three-voter cluster needs two healthy voters. A temporary outage can clear on its own. Restore connectivity first. Chomage counts the actual voting members when checking quorum. A missing leader can mean an election is in progress, even across repeated observations. Neither that observation nor a failed request confirms quorum loss. If the evidence is insufficient, restore access to the original members and confirm the leader and voting roster before making changes. Never bootstrap another cluster to repair this one.

Use this procedure only for **permanent hardware failure in a three-voter cluster**. It reuses the logical Machine, private IP and trusted keys. It is unsafe if the old host could return or its credentials were compromised.

1. From a trusted checkout, run `chomage recovery check` with the master password. Confirm the current revision, verify backups, review workloads and permanently fence the failed hardware through the provider. Keep it disconnected from every network.
2. Provision fresh Debian hardware with a distinct UUID. Keep the same logical Machine name, hostname, cluster role, WireGuard identity and private address. Set `Machine.spec.provisioning.address` to the new Debian host and update any SSH, endpoint or hardware pins in Git. Verify the SSH fingerprint independently. Commit and push any edits. Leave the failed Kubernetes Node registered for identification.
3. For a failed Machine named `beacon`, run `chomage --plan --replace-control-plane beacon`, then `chomage --replace-control-plane beacon`. Check the cluster UID, hardware UUIDs and voter ID at the prompt. Confirm removal only after fencing. Chomage verifies two surviving voters, removes the failed etcd member by ID and deletes only the stale Node with matching UID and resource version. A separate disk prompt controls installation on the replacement.
4. If interrupted while the stale Node remains, rerun the replacement command. Once the Node is absent, use ordinary `chomage` to finish enrollment. The two remaining voters must both stay healthy. Verify all three voters with `chomage talosctl --nodes <surviving-private-IP> etcd members` and check for a clean `chomage --plan`.

## Recover platform delivery

Run `chomage --plan` from the published checkout. Check the [first pending dependency](gitops.md#operator). Fix Git retrieval or registry access before changing a healthy pin. If the running operator cannot select a repair release, bootstrap will leave its delegated digest alone.

1. Disable `Cluster.spec.operator.selfUpdate` and `Cluster.spec.updater.platform` in Git. Remove the platform from any automatic UpdatePolicy. For a [strict handoff](gitops.md#platform-updates), keep the current pin until the grant is revoked.
2. Run `chomage` from the published revision. Check that the `chomage-operator-self-update` RoleBinding in `chomage-sync` is absent or has no subjects.
3. Publish a known-good version and digest in `Application/chomage` and run `chomage` again. A single recovery commit can include both edits when the running operator implements the stable sync check. Bootstrap revokes the grant before applying a manual change.
4. Verify the schema and component Kustomizations, the operator, editor and updater releases, and [all controller rollouts](gitops.md#operator). Re-enable delegation only through another published edit and CLI run.
