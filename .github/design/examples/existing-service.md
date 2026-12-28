# Try deleting Chomage

[Design](../README.md) / [Examples](README.md)

A team needs to keep reading its notes when a machine is replaced.
It already has a managed service offering a stable name, retained data
and replacement of failed instances. Assume the team can verify those
promises independently.

```text
   Team selects the service ------> Existing provider
                                         |
                                   instance moves
                                         |
   Reader checks the same note <--- Stable name
```

## What should Chomage build here?

Start with nothing. Request the service through its existing contract.
Record the agreed permissions, data location and retention. Replace a
disposable instance and check that a reader obtains the same note from
the same name. Check that the old instance no longer serves it.

A useful contribution could be a reproducible description of that
arrangement and a test of the result. Creating a second controller for
the provider's internal placement adds a competing owner.

## Change the requirement

| The team also needs | What to establish before adding anything |
|---|---|
| Recovery after losing its account with the provider | Can it restore an independently held export on a replacement? |
| An installation on machines it controls | Can it choose the capacity without giving up the behavior it relies on? |
| Changes without interactive operator access | Can the provider already act on approved, versioned declarations? |
| Evidence of which version is running | Does the provider expose a trustworthy observation of that version? |

Each unsatisfied requirement identifies a narrower problem. An export
owner might close the first gap while leaving the other conditions with
the provider. A different service might satisfy them all.

If the team wants the entire service to run on equipment it controls,
the arrangement above can fail even while the reader's test succeeds.
That additional goal justifies examining a [larger composition](infrastructure/README.md).
The outcome for the reader stays the same.
