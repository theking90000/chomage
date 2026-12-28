# Which work can be repeated after a lost reply?

[Design](../README.md) / [Composition](README.md)

A buyer asks for a copy of the manual to be sent once. A participant
submits the request and loses the reply. A replacement can still see the
original request. It cannot yet tell what happened to the delivery.

```text
     Request received ----> accepted by carrier ----> reply lost
     Request received ----> lost before acceptance

     What the replacement sees in both cases
     ---------------------------------------------------------
     One request. No recorded answer. No way to see the carrier.
```

Repeating can cause a second delivery. Staying silent can leave the buyer
with none. More frequent retries cannot satisfy both obligations.

## What changes the answer?

| Interaction available | What another participant can do |
|---|---|
| Carrier remembers a stable request identity and enforces a single delivery for it | Retry the same request under that guarantee, within its actual lifetime. |
| Carrier can prove the result and exclude a delayed earlier request | Observe the result or establish that a fresh attempt is safe. |
| Recipient can accept several copies and count them as one | Reconsider the promise and check which costs and disclosures still occur per copy. |
| Nobody can distinguish the outcomes | Keep the request unresolved. Expose which evidence or human decision is missing. |

A record written before dispatch proves an intention to send. A record
written after the reply can disappear in the gap between the effect and
the local write. Neither record alone supplies the missing behavior at
the carrier.

## Can the outcome be expressed differently?

If the buyer wants continuing access, publishing the manual at a stable
address may be sufficient. Many observations of the same copy can then
be harmless. This changes the obligation for a buyer who really needs
physical delivery. Preserve the actual need.

The same interruption can occur inside an otherwise repeatable
composition. Draw the boundary around the effect the outside can observe.
A retry of the enclosing process still has to respect that boundary.

Now let [two replacements act on the same permission](claim.md).
