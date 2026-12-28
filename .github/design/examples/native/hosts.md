# Use the host manager's own contract

[Design](../../README.md) / [Existing tools](README.md)

The team must be able to begin without a running cluster. Suppose it can
authenticate an existing host management service independently. This is
a real dependency. On equipment without that service, repeat the exercise
with the actual console and installation facilities.

```text
   Approved host intent              Verified machine and disk binding
            |                                         |
            +-----------> Host management <-----------+
                                 |
                     observed installed configuration
                                 |
                   verified membership and target API
```

One owner maintains the effective configuration of each machine, including
the network access and cluster role it requires. A native membership
owner can supply the requested role and confirm membership. Neither
independently replaces the other's configuration.

## Read the outside promise closely

Is the manager a continuous owner, or does it only run a command? A
single execution from the computer can acquire the original capacity.
For unattended repair the team must find a surviving owner with the
same verified source, scope, access and observations. If the manager
requires an interactive session for every correction, the arrangement
fails that part of the test.

A disk replacement is a different target even under the same familiar
host name. A prior decision about the old disk cannot justify erasing
its replacement. If the only available facility combines “ensure present”
with “erase whatever is attached”, reject it for unattended management.

## Establish a second independent loop

A verified target can host a native publisher for the application path.
Give it an independently established, limited source binding. Keep its
own configuration under a more restricted owner. Inspect its actual access
before it accepts any application content.

The original computer can observe and disconnect. It never needs a
second copy of the publisher's write authority. The team has delegated
new work without transferring any overlapping writer. If an initial host
tool must also move, [test a delayed write](../../composition/interleavings.md#a-writer-overlaps-a-transfer)
under the old assignment separately.

**Missing evidence to look for.** Can a fresh instance verify which cluster
already exists when the target API is unavailable? Can the host manager
identify the disk, distinguish temporary from installed media and observe
a partially finished operation? The first missing observation gives a
specific reason to reconsider the arrangement. A new machine inventory
alone supplies none of those facts.
