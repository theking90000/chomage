# What must the outside still supply?

[Design](../README.md) / [Publication example](inside.md)

A team wants its current manual to remain available after the editor's
computer is turned off. Start by drawing everything someone must supply
to the serving site.

```text
     edition to serve ------+
     bytes of that edition -+---> [ Serving site ] ---> reader gets edition
     space and access ------+
```

This site can keep answering after the editor leaves. Try replacing
its disk. The only other copy was on the editor's computer. The team
had delegated serving for as long as that disk lasted.

## Move the boundary

An independent archive can retain each accepted edition and make its
bytes available to the site. Suppose the site already knows how to fetch
a missing edition from such an archive.

```text
                      +---------- Publication -------------------+
     accepted copy -->| [ Archive ]                              |
                      |      |                                   |
                      |      +-- bytes for selected edition -+   |
     selection ------>|                                      v   |
     capacity ------->|                              [ Site ]----+--> reader
                      +------------------------------------------+
```

The operator no longer has to deliver bytes to a replacement site.
The archive still needs a copy before acceptance, independent retention
and a way to recognize the site. The site still needs a trustworthy
selection after losing its disk. The diagram of data flow alone hides
these requirements.

| Take away | Read the present copy | Replace the site and read again |
|---|---|---|
| Editor's computer, after acceptance | Yes | Yes, if the selection survives elsewhere |
| Archive, while the site has a complete copy | Yes | No source of bytes |
| Only surviving evidence of the selection | Possibly, while the old choice is valid | Cannot distinguish the intended edition |
| Only authority to publish changes | Yes, while the selection remains valid | Depends on whether the same selection can be reestablished |

## Change what the outside sees

If the archive can also serve the audience under the desired name, try
removing the separate site. If it can serve only trusted publishers,
keeping the site buys the team a narrower interface for readers.

The environment of the whole is what remains to be supplied after
connecting the parts. A fact supplied internally for one failure can
still be an external requirement after a different loss. Redraw the
boundary for the failure the operator actually wants to survive.

When two participants rely on [one spare](reserve.md), check how much of
that condition each can count on if both need it at the same time.

[Try starting from no working copy](start.md).
