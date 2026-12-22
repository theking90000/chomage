# Install or reconcile your infrastructure

Run `chomage` from your workstation to apply changes that require your privileges. Use a clean checkout of the published `main` branch and [review the plan](plan.md) first.

```sh
chomage
```

The CLI checks the current state, applies the changes it can make and verifies the result. It runs once and leaves Git unchanged.

## Install the cluster

For a [first installation](../../infrastructure/bootstrap/installation/README.md), register the `machine` public key on the Debian host. You can display it again with [`chomage recovery check`](recovery-check.md).

**Approving installation authorizes the CLI to erase the selected system disk.** Verify your backups, check the SSH fingerprint independently and confirm the machine and disk shown in the prompt before approving. Keep the CLI running through the reboot.

The CLI verifies [Talos Linux](../components/talos-linux.md), establishes the cluster and configures [Flux](../components/flux.md). When the report says `Platform ready`, check the revision it verified and the separate summary of application status.

## Apply a change

After declaring Alice’s laptop as a member of [`backbone`](../resources/network-member.md#example), run `chomage` to configure the new peer on the cluster machines. Then [export the laptop’s configuration](export.md#connect-a-device-to-wireguard).

Run `chomage --plan` again to see what remains. If a run was interrupted, [check the installation state](../../infrastructure/bootstrap/installation/README.md#recovery-after-interruption) before continuing. When you run `chomage` again, the CLI checks the current state before resuming.

Use `--replace-control-plane <machine>` only as part of the [procedure for replacing a permanently failed control plane](../recovery.md#replace-a-failed-control-plane).
