# Verify the installation after any interruption

[Design](../../README.md) / [Infrastructure example](README.md) / [Machines](machines.md)

The managed result is a machine booting the intended image from the
intended disk, carrying the owned configuration across restart and
reachable under its intended management policy. The name of the previous
action is never sufficient evidence of that result.

```text
 Current intent       Verified target       Current observations
       |                      |                       |
       +----------------------+-----------------------+
                              v
                     Compare conditions
              +---------------+---------------+
              |               |               |
         Verified match    Owned drift     Uncertain
              |               |               |
            Quiet         Safe change     Preserve host
                              |
                       Observe target again
```

## What must be visible?

| Question | Why a weaker observation is insufficient |
|---|---|
| Which machine and disk are involved? | A path can identify a different device after reboot. |
| What is the actual boot source? | A correct version can be running from temporary media. |
| What release is running? | A desired image in a configuration file can differ from the running image. |
| Which owned settings are persistent and active? | A successful apply may be waiting for a reboot. |
| Which management path works? | A handshake with a peer alone cannot verify the intended service and principal. |
| Could a change destroy data or remove access? | An acknowledgment or an old approval cannot prove the current preconditions. |

When the owner can verify a condition through an existing public tool,
use it directly. Missing boot evidence cannot be replaced with a version
comparison. Keep the unverifiable condition explicit.

Try [an installed system and temporary media with the same peer and
version](host-proof.md) to test whether an observation distinguishes them.

## Crash exercise

| Stop immediately after | What another agent with the same assignment must do |
|---|---|
| Preparing temporary access | Verify the actual boot mode and peer. Avoid regenerating irreplaceable material. |
| Changing a boot selection | Observe both the selection and what is currently running. A reboot may still be pending. |
| Issuing a destructive operation | Establish the actual outcome and whether the exact permission was spent. Never repeat from a timeout. |
| Applying configuration | Read persistent and active settings and compare again. Do not equate transport loss with failure. |
| A reboot removes SSH | Use the current authenticated path. If nothing can be verified, preserve the machine and report the gap. |

Even a new host requires explicit approval before a disk erase. See
[one irreversible change](confirmation.md). The design of [standalone
Talos enrollment](../../../talos-enrollment.md) leaves the precise approval
interaction open. [Compare the distinct powers over one host](host-access.md)
before assuming the installation owner may also inspect or erase it.

## Smallest useful proof

Start with an already installed, independently identified target. Use a
fresh environment without SSH or previous observations. Verify a match
with no writes, then detect one reversible configuration difference and
observe a safe repair. Only consider destructive installation once the
evidence and recovery questions above have answers.
