# What can silence tell the operator?

[Design](../../README.md) / [Infrastructure example](README.md) / [Diagnosis](diagnosis.md)

An unchanged report might mean an owner observed a perfect match. It
might also mean the owner stopped. Rewriting the same report every
minute would make the two cases distinguishable only to an observer
able to see those writes.

```text
   What matters                 Who can observe it?

   Does the release match?      release owner or permitted target reader
   Can the service be used?     client on the intended path
   Can repair still happen?     observer of actual corrective behavior
   Is a participant running?    owner of its execution environment
```

## Ask the question the team cares about

The service currently works. The team wants an interruption in release
publication detected within 20 minutes, including when there are no
application changes. The observer sees the same application state in
a healthy installation and one whose publisher stopped yesterday.

If a trusted supervisor already exposes a fresh observation of successful
source comparisons, use it within its limits. Process existence alone
cannot show that source authentication still works. A controlled change
in a disposable scope can exercise the path if the same policy and
dependencies actually apply. Its success cannot establish that an
unrelated protected target is writable.

## Make the cost explicit

To promise a detection deadline, account for the maximum time between
observations, time needed to obtain a result, notification delay and
the ability to notice an unavailable observer. Ten minutes between checks,
two minutes to decide and five minutes to notify leave three minutes
of margin in this example. If the check or its channel can disappear
without an independent observation, the deadline is unproven.

A check may be a separate undertaking with its own owner and authority.
It has no implicit permission to restart a service, reveal a credential
or alter an application's declared fields. Route recurring alerts through
a channel that can survive the failure they describe.

If the team only wants a fresh answer when it asks, use a direct read.
The cost of continuous supervision has to be justified by the promised
response to a failure.
