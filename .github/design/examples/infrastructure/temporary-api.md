# Can the shared API disappear at the end of a session?

[Design](../../README.md) / [Infrastructure example](README.md) / [Resources](resources.md)

Start an API for a short equipment inspection. A definition owner makes
the machine kind available. A publisher maintains the selected declarations.
An inspector verifies what it can establish about the selected equipment.

```text
     Trusted selection                      Actual host
             |                                   |
             v                                   v
         Publisher ---> temporary API -- selection --> Inspector
                            ^                              |
                            +-------- observation ---------+
                            |
                       operator view
```

End the session. Delete the temporary state in the thought experiment.
Nothing about the host should change. Start again from the same
authoritative inputs.

## What has to happen again?

| Fact lost with the API | Can a fresh session reconstruct it? |
|---|---|
| A served definition | Yes, from the definition owner and actual API behavior |
| A published selection | Yes, if the accepted input and authority are still available |
| A report of yesterday's boot source | A new observation can establish today's state. Yesterday's evidence requires separate retention if it matters. |
| A computed peer view | Yes, from the complete current set under compatible rules |
| A record of which external object this installation created | Only with independent evidence of that ownership |
| The only record that a destructive decision was spent | No. The next session cannot rely on its absence. |

Recreating a declaration can give it a new identity within the API. A
consumer must distinguish that identity from the durable equipment
assignment. Blindly treating every replay as new ownership would allow
a replacement session to adopt unrelated equipment.

## Try changing the job

Now let the session publish a provider record on Monday. Remove the
request on Tuesday. A new session sees no request and an existing
matching record. Another installation could have created it.

A protected provider assignment or independent history of the exact
effect may establish ownership. An old declaration that once requested
the value does not establish who actually created or still controls it.
The session can lose its API safely only if necessary evidence survives
or the team explicitly accepts the limit on cleanup.

## Remove the API instead

If a single inspector can use the existing inventory directly and
nothing else consumes its observations, publishing declarations to an
additional service may buy little. If several independent participants
need a protected exchange during the session, keep the service for that
purpose. Its lifetime follows from the obligations crossing it.
