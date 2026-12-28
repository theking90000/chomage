# Prove the same machine is still there

[Design](../../README.md) / [Infrastructure example](README.md) / [Machines](machines.md)

Suppose an SSH connection to `beacon` worked yesterday. Today an
authenticated Talos endpoint answers at the same address. An address
can be reassigned, a forwarding rule can change and a machine can be
reinstalled. Which evidence connects the two observations?

```text
  Independently trusted machine assignment
               |                         |
       expected identity          expected identity
               v                         v
   Provisioning observation       Running system observation
   SSH host key, hardware         API peer, hardware, boot source
               |                         |
               +------- compare ---------+
```

## Three separate claims

- **Connection.** A reachable endpoint establishes a way to exchange
  traffic. A forwarded address can differ from the host's own address.
- **Peer.** A trusted SSH host key or an authenticated API peer identifies
  the responding endpoint within a particular trust boundary.
- **Continuity.** The operation still targets the intended machine, its
  intended disk and, where relevant, the same authorized installation.
  This requires evidence that survives a change of access method.

[Machine](../../../machine.md) can publish optional SSH parameters. The owner
of the operation verifies the expected host key before using the connection.
The target cannot establish its own trust merely by returning the expected
name. A credential for logging in and evidence about the server serve
different purposes.

## One candidate arrangement

For a managed virtual machine, an independently authenticated provider may
identify the instance and its attached volume. Bind those identities to
the initial trusted access path and a verifiable handover to the expected
API peer. Verify the provider still reports that attachment and compare
what the running system can prove. Treat an unverified mapping between
provider and guest identifiers as a missing condition.

For hardware without a provider contract, identify the equivalent
independent evidence available to the operator. A hand-verified initial
assignment may be necessary. Its provenance must survive workstation loss.
Hardware strings reported by an untrusted guest alone cannot settle it.

## Counterexamples to run through the design

| What changes? | Required response |
|---|---|
| Forward the SSH address to another server | Reject the peer mismatch. Never learn a replacement key from that connection. |
| Replace the disk but reuse its path | Recheck the disk identity. Prior approval cannot cover the replacement. |
| Boot an installer presenting the expected release | Keep the installation unverified until the actual boot source is established. |
| Remove SSH after a verified installation | Continue through authenticated management access. SSH absence alone requires no repair. |

**Open.** Choose a demonstrable chain of evidence for each supported
provisioning environment. Access to an existing verified host can be
useful before destructive provisioning is justified.
