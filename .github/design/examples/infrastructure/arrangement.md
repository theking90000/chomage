# One complete arrangement to challenge

[Design](../../README.md) / [Infrastructure example](README.md) / [Team's test](../team.md)

Choose a concrete placement so the interactions can be challenged
together. This particular team accepts an interruption after a machine
loss. It wants routine application work and backup protection to continue
with the first computer offline. Replacing hardware may require a person.

```text
     One private repository, independently protected acceptance rules
                 |                                  |
          machine choices                   application choices
                 |                                  |
                 v                                  v
       [ Maintain capacity ]             [ Operate applications ]
                 |                                  |
          beacon and atlas -----------> target API and workloads
                 |                                  |
          publisher assignment -------> independent source reader
                                                    |
                           +------------------------+-----------+
                           v                        v           v
                     notes service             team-notes    public name
                           |                        |
                      client check              outside backup
```

## What the team actually supplies

- Independently established access to the repository, equipment and
  external accounts. The original computer can use those powers for
  the assignments it holds. The team preserves a separate way to
  reestablish them.
- One effective operating system configuration per host. For this trial
  assume `beacon` already has the intended installation. `atlas` has an
  independently verified provisioning path. Machine and private
  [network selections](private-network.md) describe their intended use.
  The owner here maintains the [cluster role](cluster.md) as part of
  the effective configuration. No standalone enrollment competes for
  the same host.
- A trusted workload assignment and narrow source reader for the
  surviving target. The reader can publish only the approved application
  scope. Treat everything its repository credential can read as visible
  to it, even when it publishes only a subset.
- A permitted data location, approved holders of the necessary secrets,
  an independent backup account and a verified way to reclaim the name.

## Choose the actual management paths

The team selects these members of `backbone`, subnet `10.68.0.0/24`.
Each has its own key. Both host operations explicitly select `laptop`
as the source in this trial.

| Purpose | Member | Private address | Transport endpoint |
|---|---|---|---|
| Manage `beacon` | `beacon-backbone` | `10.68.0.1` | `192.0.2.10:51820` |
| Initiate management sessions | `laptop` | `10.68.0.2` | Initiates contact |
| Manage `atlas` | `atlas-backbone` | `10.68.0.4` | `192.0.2.40:51820` |

These are synthetic choices. A name or number confers no privilege.
The [relay move](relay-move.md) varies the network separately.
The publisher on the target needs no management member. Verify that
the application, data path and control plane continue without `laptop`.

## Who maintains what?

The capacity composition owns host configuration, management reachability,
the selected membership and the [assignment of the publisher](two-targets.md).
It can use a temporary API to exchange protected declarations. The durable
facts needed to replace that API must exist elsewhere.

Assume `beacon` supplies the control plane and `atlas` runs the workload
and database. The team brings an independent copy of the existing test
dataset. After verifying `atlas`, the data owner restores that copy to
an isolated destination and checks `N-1000` before enabling the release.
No prior contents of a provisioning disk are assumed disposable.

The target's own supervisor maintains the publisher process
from its assigned workload. The publisher maintains application requests.
Existing owners reconcile the release, access, service exposure and data.
They use the target's API for the declarations and observations they share.

For this trial an independent issuer recognizes the target's assigned
workloads. Assume the source and artifact readers can reacquire limited
access after losing their sessions. The supervisor can [obtain the
publisher image](first-pull.md) without a running publisher.
A separate authorized holder can open the selected `notes-db-3` record
and maintain the [native Secret](application-secrets.md).
An independent recovery holder can recover the same version. The source
reader does not need to open it. These are assumptions to test, including
who can change or run code as each holder.

The target keeps working without the capacity composition **only** for
conditions it can maintain itself. Any required ongoing renewal or repair
of host access needs its own surviving owner. No ability to erase a disk
or replace the source of trust moves with the application publisher.

## How to reject it

Follow the [specific interactions](arrangement-edges.md) and
[run the loss exercise](arrangement-loss.md). If a needed observation
has no credible owner, or a proposed limitation cannot be enforced, this
arrangement fails that requirement. Compare [existing tools alone](../native/README.md)
before adding software.
