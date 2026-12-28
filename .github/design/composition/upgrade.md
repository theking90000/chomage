# Can either participant change first?

[Design](../README.md) / [Composition](README.md)

A publisher announces a document by address. Readers assume that every
address stays usable indefinitely. The publisher now wants to retire old
copies after a deadline and add an expiry time to each answer.

```text
   Old answer       address
   New answer       address + usable until
```

An old reader can ignore an unfamiliar field and still parse the new
answer. That is precisely the danger. It can keep using the address
long after the publisher has reassigned it.

## Test the meaning of mixed versions

| Publisher behavior | Reader behavior | Can the publisher reuse addresses safely? |
|---|---|---|
| Promises indefinite use | Keeps answers forever | No |
| Promises indefinite use | Understands deadlines | No deadline has bounded the earlier promises |
| Enforces deadlines immediately | Keeps answers forever | No. Previously valid readers can reach the wrong copy |
| Issues bounded answers to compatible readers | Honors the deadline | Only for answers and addresses covered solely by the new promise |

Even upgrading **every current process** may leave old answers in files,
bookmarks or disconnected clients. The obligation can outlive both
participants. A software version survey cannot recover that evidence.

## Keep the old promise where it still applies

```text
   Earlier address range --> retain or forward under original terms

   Fresh address range ---> time-bounded answers ---> compatible readers
```

Use fresh addresses for the new contract, or establish that all earlier
uses are finished. An old consumer can keep the earlier behavior if the
owner is willing to maintain it. If the audience cannot be identified and
the old promise cannot be kept, the change requires a different agreement.

## Can we roll back?

After a bounded answer has been issued, reverting to a reader that ignores
deadlines can also be unsafe. Verify the obligations that survive the
reversal. Reverting the program cannot take back an answer already in use.

Compare [changing the boundary](cuts.md) and
[replacing one participant](substitution.md).
