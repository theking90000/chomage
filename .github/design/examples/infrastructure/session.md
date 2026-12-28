# Does unlocking a session require an agent?

[Design](../../README.md) / [Infrastructure example](README.md) / [Identity](identity.md)

An operator can establish a private session on a trusted device. A
workload can obtain a different session from its execution environment.
Each can be used only for the operations and duration the issuer and
target will honor.

## One operation

```text
   Operator ---- unlock ----> session holder
                                    |
                       limited private operation
                                    |
                            verified result
```

For a single authorized operation, the holder can use an existing client
or library and release the session when done. An encrypted declaration
can identify a recipient. A public identity record can help a publisher
find that recipient. Publishing either one cannot unlock private material.

If a caller needs only to commit a permitted edit, a trusted writer can
perform it under its own limited access. Handing the caller the entire
unlocked session would change who can act.

## A continuing obligation

Now a delegated publisher must remain able to authenticate through
session expiry and restart. An existing issuer can own issuance. A
supervisor can maintain the conditions for the publisher to acquire a
limited session. The publisher verifies it has the intended access.

```text
   Trusted assignment ----> issuer ----> session for one publisher
          ^                                   |
          |                                   v
   Independent owner                read selected repository
```

If renewing that assignment is itself an outstanding obligation, give
it an owner that can observe and correct it. An agent is justified by
the continuing condition it can maintain. A process periodically copying
a principal's name into another record would leave this one unresolved.

## What about a master identity?

An installation may deliberately keep an independently recoverable
opening capability for selected material. Specify its actual reach.
Ability to open one sealed record, direct a deployment, issue a new
assignment and erase a disk require separate justification. None follows
from the label `master`.

When that holder is absent, any operation that depends solely on it must
wait. To delegate an operation, establish appropriately limited access
for its new holder. Test [the next restart](absence.md) before relying
on it. Publishing the broader capability to every participant would
collapse the intended separation.
