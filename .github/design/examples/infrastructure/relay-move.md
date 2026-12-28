# Can both endpoints change relay without losing contact?

[Design](../../README.md) / [Infrastructure example](README.md) / [Live network changes](network-changes.md)

Suppose `laptop` and `phone` can communicate only through a common relay.
Both `beacon` and `atlas` are available throughout. Each endpoint selects
one relay for the other endpoint's address. The relays do not forward to
each other. In this example a path works only if both endpoints select
the same relay.

Write `B` for `beacon` and `A` for `atlas`. The first letter is the laptop's
choice. The second is the phone's. One change affects one endpoint.

```text
                      BA   interrupted
                     /  \
                    /    \
       start   BB          AA   intended
                    \    /
                     \  /
                      AB   interrupted
```

Every possible path from `BB` to `AA` through these changes visits `BA`
or `AB`. Retrying, swapping the order or issuing both changes concurrently
cannot rule out the intermediate state. Both final configurations can be
correct and the move can still violate continuous reachability.

## Change one assumption

| Alternative | What must be established |
|---|---|
| A separate management path | It survives both mixed configurations. It permits repair of either endpoint. Client traffic can still have an interruption. |
| A second independent serving path | The clients that require uninterrupted service can actually use it during the transition. |
| A coordinated change at the effect | The network enforces the joint transfer as observed by clients. Two acknowledgments alone cannot show this. |
| An agreed interruption | A remaining owner can finish or recover the change without the lost path. The allowed outage covers that interval. |

If the only way to change the second endpoint uses the now interrupted
path, even an accepted outage leaves the move stuck. A timer at the
initiating computer cannot repair an unreachable endpoint.

## What this says about ownership

The topology owner can expose both final views. The owner applying a
change needs evidence about viable intermediate states and access to
the affected endpoints. An operator can choose which continuity promise
is required. A topology revision cannot silently relax that promise.

This result follows from the communication assumptions in the example.
It does not describe every network or require a universal migration agent.
