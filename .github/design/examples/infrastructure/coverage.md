# Can almost every application install from one change?

[Design](../../README.md) / [Infrastructure example](README.md) / [Applications](applications.md)

Treat **98%** as a proposed automation target to test. No result has
been measured. “Accepts a chart” and “a team can use the installed
application without another person intervening” ask different questions.

```text
     one authorized submission
                 |
          accepted intent
                 |
     ordinary owners work unattended
                 |
     client verifies the promised behavior
```

## Decide what to count before trying

Take the applications the team actually wants, including difficult ones.
Keep one declared installation per application for the primary comparison.
Fix its upstream version, required features, expected permissions, target
conditions, first usable action and allowed delay. Report variations
separately so one popular chart cannot dominate the count.

Freeze the common starting environment. Include work needed specifically
for a new application, even if somebody could hide it in an earlier setup
session. Record the shared preparation cost separately.

| Record per application | Question |
|---|---|
| One submission | Did one authorized proposal reach a working service with no further human input? |
| No administrator | Could the requester supply any additional necessary input without administrative intervention? |
| Installation effort | Did an engineer have to write a new integration or patch the upstream application? |
| Effective authority | Did the installation stay within the permitted effects, including indirect access? |
| Continued operation | Can the installation repair drift, restart and renew access with the original computer off? |

A delegated producer may publish a generated credential in another commit.
That remains one human submission. Report the extra automated publication.
If the requester must later supply an existing token, the installation can
pass “no administrator” while missing “one submission”.

## Keep failures in the denominator

Count a missing capability, rejected required privilege, unavailable
provider, unresolved input, unsupported chart or unverified outcome as a
miss for the requested installation. A correct refusal can be a success
for containment and a miss for automation at the same time. Keep negative
tests for deliberately unauthorized actions separate.

For example, 49 successful applications out of 50 give 98% on **that
list**. They cannot establish a rate for all upstream software. Check
human, dashboard and automated submissions under equivalent authority.
Report discrepancies per route. Compare [a team with a release bot](writers.md)
only after accounting for the difference in their assigned powers.

[Try representative application shapes](profiles.md) before choosing a
new abstraction. When a real installation fails, improve the interaction
that failed and repeat the original comparison.
