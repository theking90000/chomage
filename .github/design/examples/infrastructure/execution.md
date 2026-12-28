# Delete the common runtime from the drawing

[Design](../../README.md) / [Infrastructure example](README.md) / [Distributions](distributions.md)

Suppose an established source publisher and a release controller can
each run under their own supervisors. Both already use the same target
API. The operator wants the target to reflect accepted releases.

```text
   Supervisor A                              Supervisor B
        |                                         |
   Publisher ------> selected release ------> Controller
                                                 |
                                         observed application
```

Each supervisor ensures its participant runs. The publisher restores
the selected request. The release controller restores its effects.
The request and its public observations carry the interaction. Neither
participant knows the other's execution schedule.

Which missing behavior justifies a [common reconciliation contract](../../../base.md)
in this arrangement? None has yet appeared.

## Give the operator a different requirement

A person wants to run several cooperating tools during one short session.
The session should stop once nobody can make further immediate progress.
They need to know why a particular machine was left alone.

```text
     One invocation                         Facts in the world
          |                                         ^
          +---- allow each tool to observe ---------+
          |
          +---- revisit after relevant changes
          |
          +---- return remaining questions
```

A common way to signal a useful revisit may help. An invocation can
bound its work and summarize outstanding conditions. A tool should
still reconfirm its facts after losing all execution history. A
short-lived session cannot prove that a dependency will never return.

## Stop one observation too early

The [Machine definition and its publisher](composition.md) share a
temporary API. The publisher runs first and sees that the kind is missing.
The definition owner then establishes the kind and verifies its own work.

```text
     Publisher          Definition owner             Enclosing session
     kind missing                                   keep the question
                        kind now served             can revisit publisher
     publish instance                               revisit affected work
     match verified                                 report the result
```

If the session stops because the last participant is satisfied, the
requested instance can remain absent. A signal that the kind became
available is enough to justify another observation. The session needs
no knowledge of the schema. A change to an unrelated condition may
also warrant another visit even while part of the work remains blocked.

Now remove the source entirely. No participant in this session can
restore it. Repeating the round immediately cannot help. Preserve that
explanation and finish independent work. A continuous owner can arrange
to observe again when the external condition may have changed.

## Which mechanisms survive the change?

| Candidate | Remove it first | What could justify keeping it |
|---|---|---|
| Shared invocation interface | Existing tools run independently | Several owned participants must report progress to the same caller with the same meaning. |
| Repeated rounds | Existing observation mechanisms revisit affected work | A bounded session would otherwise stop before an enabled participant can observe again. |
| Parent and child process protocol | Native supervision already owns lifetimes | A necessary participant must be replaceable independently while sharing a specific session's lifetime. |
| Temporary shared API | Direct native interfaces already supply the observations | Required consumers rely on a common protected contract before any suitable API exists. |

Independent scheduling may meet one requirement while failing another.
Even when a common invocation helps, a shared observation service and
a process protocol require their own justification. A parent responsible
for scheduling children has no reason to interpret a network declaration.

Try [losing the parent](lifetime.md) and [comparing the interaction graph](composition.md)
before choosing the implementation.
