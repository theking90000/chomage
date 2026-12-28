# Take one machine away

[Design](../../README.md) / [Two machines](README.md)

The application and its database have different lifetimes. Does the
split earn its place? Compare the work after losing each machine.

```text
       Loss of beacon                      Loss of atlas

    replacement application               surviving application
                |                                    |
                v                                    v
        existing database                   restored database
```

## Lose the application host

An independent host owner verifies a replacement, establishes its release
subscription and assigns it limited access to the existing database.
Exclude the old application host before allowing competing writes where
that matters. Verify the running release and the database through the
application. Restore the public path after establishing the endpoint's
identity.

What should remain quiet? The database still contains the original data.
The backup service has no reason to create a different dataset. A
credential bound to the old host might have to change. Reusing the
host's name cannot establish that the credential still belongs there.

## Lose the database host

The application can still be running. It cannot safely accept writes
unless it can reach the intended dataset. Prevent creation of an empty
replacement under the same name. Identify the latest usable consistent
export, restore in isolation and verify the user's note before rebinding
the application. Exclude old writers.

Here the application owner may need a new address or account. It should
have no reason to choose a different software release unless the restored
format requires a compatibility decision.

## Lose both

Independently preserve the accepted release, package availability,
configuration, target assignments, means of reestablishing access and
usable backups. Remove the original computer from the exercise too.
The independent records can live with different providers. Test the cost
of obtaining an agreed set after loss.

The split may simplify one replacement while making total recovery
harder. Keeping both on one host is a serious alternative if they always
move together. It changes the failure the operator has to tolerate.

**Limit.** Two machines with different jobs provide no redundant serving
capacity by themselves. This arrangement accepts an interruption.
[Compare the service promise](../direct.md) before assuming a replacement
must be transparent to clients.
