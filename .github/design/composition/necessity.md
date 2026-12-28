# What if no agent is needed?

[Design](../README.md) / [Composition](README.md)

A reader needs a specific manual tomorrow, while disconnected. A verified
copy on the reader's device already meets the need. Assume the device and
its contents survive the trip.

```text
     Publisher ---- selected edition ----> Reader's device

     Tomorrow, disconnected

     Reader <-------- opens a copy ------- Reader's device
```

Remove the directory, the serving site, the archive, ongoing publication
and every autonomous process proposed for this task. Keep the ability to
recognize the correct copy. What can the reader no longer do? Nothing
required for the trip.

## Change the promise by a word

The reader now needs the **current** manual. While disconnected, they can
observe exactly the same bytes in two different worlds.

```text
     World one       publisher kept A      reader sees A
     World two       publisher chose B     reader sees A
```

No local decision can distinguish them. A continuously running process
cannot produce the missing observation. Neither can a different document
format or a more detailed report.

One option is for the publisher to commit to A through the trip. That
restricts the publisher. Another is for the reader to accept the latest
edition verified before departure. That changes the reader's promise.
Maintaining connectivity would change the environment. The person who
requires the outcome has to accept the trade.

## When autonomous behavior earns its place

The device regularly reconnects. The reader now expects the latest
accepted copy to appear by the end of a sufficiently long connection,
even when nobody remembers to fetch it. An existing synchronizer could
own that condition. It needs to distinguish an accepted edition from a
draft and preserve a working copy during an interrupted update.

The reason to keep that behavior is the unattended change it handles.
The trip alone gave us no reason to invent a recurring task. The new
promise still gives us no reason to prescribe one shared execution
model, one channel for all interactions or one fixed collection of
participants.

[Build a larger publication](inside.md) only when someone needs the
additional behavior. Try [letting one existing owner maintain it](control.md)
before splitting the work.
