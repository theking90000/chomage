# Can an authentic old checkout prove current permission?

[Design](../../README.md) / [Infrastructure example](README.md) / [Confirmation](confirmation.md)

A replacement operator recovers the approved source and its private
opening material. The checkout contains a decision about a particular
disk. Consider two possible histories.

```text
    A     decision published --------> no later change

    B     decision published --------> consumed or withdrawn
                |
                +---- only surviving checkout in either case
```

The same bytes can be authentic in both histories. The operator can
verify who approved them and open the same credentials. Neither fact
distinguishes the histories. Even finding the original disk unchanged
can be consistent with a decision already claimed before an interruption.

## Which owner can distinguish them?

An authority that retains current decisions outside the lost system
might be able to establish that this decision is still usable. A target
may itself retain and enforce the relevant history. An independently
recoverable, protected record can support the distinction if stale copies
and competing writes cannot restore a previous permission.

A recovered API containing yesterday's `unused` value does not supply
this guarantee. Neither does a second copy of the same checkout.

## What may continue?

The replacement can still identify equipment through an independent
provider, inspect a permitted service or restore unrelated data in
isolation. It must withhold the destructive dispatch. A new review may
be appropriate once the exact current state is known and any old
dispatcher can no longer act on the earlier decision. New consent
alone cannot prevent a delayed old request.

## Is a special authorization system necessary?

The owner of the actual loss must be able to enforce the required
property. An existing provider can already own single-use decisions
or an independently controlled human action can keep that effect
outside unattended operation. A new record type alone supplies no
such assurance.

See [two workers sharing one decision](../../composition/claim.md).
Even perfect ownership of a claim cannot prove that the target carried
out the requested operation. The [enrollment question](../../../talos-enrollment.md#what-does-when-authorized-mean)
therefore stays open for each actual execution environment.
