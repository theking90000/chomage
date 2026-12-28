# Who reconciles the whole?

[Design](../README.md) / [Composition](README.md)

A team wants its service reachable by name after the serving machine
changes. Assume one participant maintains a usable location for the
service. Another keeps the name directed to the verified location.

```text
     Desired service ---> [ Placement ] <--- machine observations
                                 |
                          usable location
                                 v
     Desired name ------> [ Naming ] <------ directory observations
                                 |
                          published address
                                 v
                       Reader uses the name
```

Nobody receives an instruction to “repair the whole”. A machine failure
makes Placement's own observation differ. Its repair changes the
location. Naming now has a reason to correct its own record. A reader
can use the same name again once the changes reach them.

From outside, the composition has corrected the failure. There need
be no additional process around these participants.

## Now break the argument

Imagine the machine answers probes inside its building. The directory
contains the right address. Readers outside the building cannot reach
it. Both participants have kept the narrower promises they actually
implemented.

```text
     What Placement checked             What readers need
     ----------------------             -----------------
     serving inside the building   ?    serving from outside
```

Someone has to own the missing condition if the team promises outside
access. The existing location owner could check reachability from the
intended audience. A network operator might already maintain the route.
A separately placed observer can expose a failure neither owner can see.

An observer that can only report the failure improves diagnosis. It
cannot restore access on its own. For autonomous repair, follow the
observation to an owner that can distinguish the cause, make a justified
change and verify that the affected audience recovered.

## The question at the next scale

A larger service may rely on this name to deliver a report. Does it
need to know which machine failed? Only if that fact changes what the
larger service must do. Otherwise it can rely on the smaller promise
and handle the interruptions that promise allows.

The team is still accountable for what it offers. The engineering
question is whether the interactions inside the boundary actually
deliver it. Repeating the word “reconcile” one level higher supplies
no missing observation or power.
