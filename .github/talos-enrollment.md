# TalosEnrollment

> **Scope.** This proposal concerns a standalone installation. See
> [the cluster example](design/examples/infrastructure/cluster.md) before
> choosing who owns the configuration of a cluster member.

**Design proposal.** A `TalosEnrollment` declares that an existing machine
should boot a particular standalone Talos installation and remain manageable
through a declared WireGuard network. Kubernetes, etcd and cluster membership
are outside this scope.

Suppose the original workstation is lost and the machine no longer offers
SSH. A fresh run on a replacement workstation must be able to identify the
same host using recovered declarations, credentials and trusted evidence.
If the installation matches, the run must converge without writing anything.

## What belongs to enrollment?

```text
Operator                  Resources                TalosEnrollment reconciler
   |                                                        |
   +---- declares ------> TalosEnrollment <---- reads ------+
                          TalosEnrollment CRD <- maintains -+
                          Machine             <- reads -----+
                          NetworkMember views <- reads -----+
                                                            |
                                      observes and corrects |
                                                            v
                                                     Real machine
                                                     + Boot disk
                                                     + Talos release
                                                     + Native configuration
                                                     + WireGuard identity
                                                     + Management access
```

The operator owns the declaration. TalosEnrollment maintains its CRD and
reconciles the installation on the host. It verifies that the machine boots
the intended Talos image from the intended disk. It maintains the persistent
and live settings it owns, including WireGuard membership and authenticated
management access, and preserves unrelated settings.

[Machine](machine.md) names the host and can describe initial SSH access.
[Network](network.md) derives each member's desired topology. TalosEnrollment
reads these resources without modifying them or invoking their reconcilers.
It uses the [Talos library](talos.md) for native configuration and API calls.
There is no separate Talos resource.

## Which machine and which identities?

This fragment shows the three references. The installation fields remain open.

```yaml
kind: TalosEnrollment
metadata:
  name: beacon
spec:
  machine: beacon
  network:
    member: beacon-backbone
    accessFrom: laptop
```

```text
TalosEnrollment "beacon"
  |
  +-- machine ------------> Machine "beacon"
  |
  +-- network.member -----> NetworkMember "beacon-backbone" --+
  |                                                           +--> Network "backbone"
  +-- network.accessFrom -> NetworkMember "laptop" -----------+
```

`member` selects the identity installed on the host. `accessFrom` selects
the identity the reconciler uses to reach it. These are two distinct,
ordinary members. TalosEnrollment requires current views from the same
network and revision. No name or address carries an administrator role.

## How the two views are used

```text
Configuring the machine

  member view + matching key + installation intent
                         |
                         v
              Native Talos configuration
                         |
                         v
              Persistent and live settings

Reaching the machine from TalosEnrollment

  accessFrom view + matching key
               |
               v
  Userspace WireGuard ---> TCP to member's private address
                                      |
                                      v
                            Open connection + TLS settings
                                      |
                                      v
                                Talos client <----> Talos API
```

TalosEnrollment opens and closes the
[userspace network](network.md#userspace-connections). It shares one device
across connections from the same member. The Talos client takes ownership
of one open connection and authenticates the peer. On connection loss,
TalosEnrollment decides when to open a new connection and observe again.

Changing only `accessFrom` changes which peer initiates the connection.
It grants no Talos privileges and creates no firewall rule. If the target's
topology and access policy still match, this edit requires no host writes.
If the selected member is unavailable, the reconciler reports the problem
and never silently substitutes another member.

## Reconcile from observations

Start each pass by resolving current intent and observing the machine.
An existing installation can already satisfy the declaration. When authorized,
TalosEnrollment may use the SSH access described by Machine for initial
provisioning. Verify the trusted SSH host key on every connection. Debian
and SSH can disappear once the machine boots Talos.

```text
  Desired installation + fresh observations
                    |
                    v
  Can we establish identity and current state? --- no ---> Preserve the host
                    |
                   yes
                    v
  Do all managed conditions match? -------------- yes --> Converged
                    |
                    no
                    v
  Recheck intent, ownership, authority and preconditions
                    |
             change justified
                    v
  Apply the smallest correction and observe again
```

| Observation | Response |
|---|---|
| An authenticated Talos API reports the expected release | Verify the boot disk and managed settings. Temporary media can run the same release. |
| The verified host runs another OS | Establish whether provisioning is authorized and safe for this host and disk. |
| The installed Talos release differs from the desired release | Evaluate the release change against the verified installation. Preserve the existing installation if authority or recovery is uncertain. |
| Network publishes a changed peer view | Compare it with the host and repair only the owned differences. Preserve a way to recover access. |
| The API is unreachable and the current installation is unknown | Preserve the host and report `Unknown`. A failed connection cannot establish that Talos is absent. |
| A required operation is denied | Report `Blocked` and preserve the host. |

After a change, return `Pending` for another round. At convergence, write
nothing. An acknowledgement, a saved phase or a previous status cannot
establish the current state.

### Interruption and withdrawal

Erasing a disk requires explicit approval for that exact machine, disk and
change. If the process stops after dispatch, the installation may already
be underway. Observe the actual machine before deciding what remains to do.
An uncertain outcome cannot justify repeating the erase.

Confirmed withdrawal of a `TalosEnrollment` stops management and leaves the
installation intact. A missing Machine or NetworkMember is an unresolved
dependency. A failed inventory read cannot establish withdrawal.

## What does “when authorized” mean?

**Open question.** Does the proposed [Authorization](authorization.md)
model fit enrollment? Review it alongside [Credentials](credentials.md)
using the example of `beacon`, whose Machine references the SSH key
`beacon-ssh-1`. Declaring how to reach a host grants no permission to act.

- Who may request inspection of `beacon`, and who verifies that request?
- Who may receive the key? If it grants root access, where can a narrower
  permission to inspect the host actually be enforced?
- Who authorizes a boot change or installation, and who checks the actual
  effect immediately before it happens?
- How does a fresh run establish whether an approval for an irreversible
  change has already been used?

The same custody question applies to WireGuard. The library runs inside
TalosEnrollment, so the process holds every private key it passes to the
library. Naming a member alone cannot establish authority to receive its key.

## Other open questions

- How should the declaration select the image and installation disk, and
  which native Talos settings does enrollment own?
- How do we establish first contact before the target has WireGuard, prove
  continuity from SSH to Talos, and verify the actual boot disk after restart?
- How are the SSH, WireGuard and Talos credentials selected, delivered and
  recovered independently of the original workstation?
