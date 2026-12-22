# Replace a failed control plane

Use this procedure only for **permanent hardware failure in a three-voter cluster**. The replacement reuses the Machine’s private address and credentials. Stop if the old host could return or its credentials may have been compromised.

## Verify the failure

Run `chomage --plan`. Restore connectivity where possible and [check the voting members](talosctl.md). A missing leader can mean an election is in progress. A failed request alone cannot establish quorum loss. Confirm that the two surviving voters are healthy. Never initialize another cluster to repair this one.

From a trusted checkout, run `chomage recovery check`. Verify the published revision and your backups, and review the affected workloads. **Permanently disconnect the failed hardware from every network through your provider.**

## Prepare the replacement

Provision a fresh [Debian host](install.md#before-you-start) with a different hardware UUID. Leave the failed Kubernetes Node registered so the CLI can identify it.

Keep the Machine name, hostname, cluster role, WireGuard identity and private address. Update `Machine.spec.provisioning.address` and any SSH, endpoint or hardware details that changed. Verify the SSH fingerprint independently. Commit and push the changes.

## Replace the voter

For a failed Machine named `beacon`, review the replacement plan.

```sh
chomage --plan --replace-control-plane beacon
```

If the plan identifies the intended machine and the old hardware is permanently disconnected, start the replacement.

```sh
chomage --replace-control-plane beacon
```

Check the cluster UID, both hardware UUIDs and the voter ID before confirming removal. The CLI verifies the two surviving voters, removes the failed etcd member by ID and deletes the stale Node only if its UID and resource version match. **Installing Talos on the replacement requires separate approval to erase its disk.**

## Verify membership

Keep both surviving voters healthy. If interrupted, check whether the stale Node still exists. While it remains, rerun the replacement command. Once it’s gone, run `chomage` to finish enrollment.

Use `chomage talosctl --nodes <surviving-private-ip> etcd members` to confirm all three voters. Check that `chomage --plan` reports no remaining work.
