# An operator asks whether the update worked

[Design](../../README.md) / [Infrastructure example](README.md) / [Applications](applications.md)

The team accepted `r42`, a change from `notes` 1.4.0 to 1.4.1.
At 12:08 the old version can still serve traffic. An observer can read
the authoritative revision, the target requests and the client result.
It cannot currently reach the release controller's diagnostics.

```text
   notes.example.test                       team target / namespace notes

   Selected       r42   1.4.1    accepted at 12:02
   Published      r42   1.4.1    target request verified at 12:04
   Adoption                       unknown, release observation unavailable
   Client         r41   1.4.0    read succeeded at 12:07 from public edge

   A client still reached 1.4.0. Adoption of 1.4.1 is unverified.
```

Times are UTC. Assume the client can verify the exact serving build and
a trusted binding connects it to `r41`. If several revisions use the same
build, omit that revision from the client line. An ordinary application
may expose no reliable build identifier at all.

## Follow one disagreement

```text
     Accepted r42 ---> target request r42 ---> release and workload
                                                      |
      public observation <----- route <------- serving endpoint
```

- If publication still shows `r41`, inspect source selection and the
  publisher's target access. Restarting a healthy workload cannot help.
- If the target request matches, inspect the release owner and admission
  evidence. Identify any missing artifact, credential, policy or capacity.
- If the replacement is serving internally, compare the selected route
  and what a new connection reaches through the intended name.
- If one client reaches the new version, check which other clients still
  rely on the previous answer before claiming the transition is complete.

## A view can be disposable

A CLI or dashboard can compose these observations on demand. It may show
last known facts with their times and limits. It owns neither the release
nor its repair. It cannot infer a failure cause from missing permission
to inspect a controller.

An observer needs only the public evidence necessary for the decision.
The operator can learn that `notes-db-3` has not been adopted without
seeing its value. Protect sensitive names and other tenants' observations
as well. A request to reveal more detail is itself an access decision.

See [how evidence composes](../../composition/evidence.md) and
[what silence means](silence.md).
