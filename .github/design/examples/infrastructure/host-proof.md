# Two machines that give the same answer

[Design](../../README.md) / [Infrastructure example](README.md) / [Installation](installation.md)

A fresh observer reaches a particular authenticated peer at the expected
private address. It reports the selected operating system version.
Can the observer conclude that the intended installation is present?

```text
     Possible reality                 Observations available

     Installed on selected disk ----+
                                    +---> same authenticated peer
     Booted from temporary media ---+     same version
                                           same private address
```

Assume both environments have access to that peer identity. A program
restricted to these observations has to give the same answer in both
cases. Neither “installed” nor “needs installation” is justified.
Repeating a configuration write until the version matches would do
nothing to resolve this ambiguity.

## An observation that could change the decision

For a candidate environment, try to establish the connection between
the independently assigned host, the actual active boot source and the
intended persistent device. The owner of that evidence must be able to
distinguish the two cases. Repeating the test with a different temporary
image that happens to expose a different address proves less.

| Evidence offered | Remaining question |
|---|---|
| A provider lists the intended attached disk | Which device is actually supplying the running system? |
| A management service reports the selected next boot device | What supplied the current boot? |
| An authenticated guest reports a device path | Can that path be bound to the selected physical disk and the trusted observation point? |
| A trusted observation establishes the active disk | Do the selected persistent and live settings also match? |

## Consequence for the proposed client boundary

The [small Talos client contract](../../../talos.md) can establish a
reported release and submit configuration. Those operations alone do
not answer the boot question. A provider observation, another native
read or a different enrollment owner could supply the missing evidence
if one is actually available.

A smaller first promise is to report the verified peer and version.
That may already help an operator. Keep installation unverified until
the additional observations can be demonstrated. A transport failure
or ambiguous answer cannot justify erasure.
