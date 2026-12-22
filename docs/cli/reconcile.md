# Apply privileged changes

Run `chomage` from your workstation when a change requires privileges you keep outside the cluster. For example, adding Alice’s laptop to [`backbone`](../resources/networking/network-member.md#example) requires updating WireGuard on the cluster machines.

Use a clean checkout of the published `main` branch. [Review the plan](plan.md) first. If you’re setting up a new cluster, follow the [installation guide](install.md).

```sh
chomage
```

The CLI checks the current state, applies the changes it can make and verifies the result. It runs once and leaves Git unchanged. Use `chomage -v` to follow its progress.

For Alice’s laptop, [export the configuration](export.md#connect-a-device-to-wireguard) and install it on the device. Run `chomage --plan` again to check what remains.

## If a run stops

Check the [reported problem](diagnose.md) before retrying. An operation can succeed even if its reply never arrives. Each new run checks the current state before resuming.

- [Resume an interrupted installation](install.md#if-installation-stops)
- [Recover a stalled Chomage update](update-chomage.md#if-an-update-stalls)
- [Replace a permanently failed control plane](replace-control-plane.md)
