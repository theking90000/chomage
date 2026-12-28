# Can the whole work while a part is unavailable?

[Design](../README.md) / [Composition](README.md)

A reader can fetch the same immutable manual from either of two sites.
Both sites are known. Either path alone is sufficient and a failed path
cannot return a wrong edition. Assume the reader can actually select
a working path.

```text
     Reader ----+----> Site A ----> edition B
                |
                +----> Site B ----> edition B
```

The reader asks “Can I read the manual now?” The operator also asks
“Could either site fail and still leave a working copy?” One status for
the whole cannot answer both.

| Site A | Site B | Available now? | Are both sites working? |
|---|---|---|---|
| Works | Works | Yes | Yes |
| Works | Unknown | Yes | Unknown |
| Works | Failed | Yes | No |
| Unknown | Unknown | Unknown | Unknown |
| Unknown | Failed | Unknown | No |
| Failed | Failed | No | No |

A known working path answers the first question. The failed site still
needs repair. Suppressing that failure would hide the loss of redundancy.
Refusing a valid read until both recover would impose a condition the
reader never asked for.

## Check the limits of this calculation

For a fixed set of interchangeable paths, the number known to work is
a lower bound. Add the unknown paths to get an upper bound. If a reader
needs two paths and only one can possibly work, the shortfall is known
even while some observations are missing.

That arithmetic does not establish independent failure. Two sites can
both work through the same [limited capacity](reserve.md), account or
directory. Losing one building may disable both paths.

If an unavailable observer means that a site might serve another team's
private document, the original assumption about harmless failure is
false. One safe path cannot make an uncontrolled unsafe path acceptable.

## Which owner keeps working?

The reader can use the verified copy. The failed site's owner can
continue repair. The enclosing publication can report what it can
supply now and which additional promise remains unmet. The decision
follows from the outside promise and the [evidence it needs](evidence.md).
Counting successful participants is useful only after those are known.
