# One service, seen at different scales

[Design](../../README.md) / [Infrastructure example](README.md)

A reader wants to save a note and read it again tomorrow. A team operates
the service. A maintainer needs to replace one part without understanding
everything else in the installation.

## From the reader

```text
     Reader --- save ---> [ notes.example.test ] --- acknowledge ---> Reader
     Reader --- read ---> [ notes.example.test ] --- same note -----> Reader
```

This is already a useful contract. The reader can check it without
knowing how the team accepted a release or where the data lives.

## From the service operator

```text
   Approved release ----> [ Running application ] <---- usable capacity
                                    |
                              reads and writes
                                    v
   Retention policy ----> [ Team database ] --------> recoverable copy

   Serving application -> [ Public access ] --------> verified name
```

The application can be replaced while the database stays. A route change
can leave both untouched. A backup can fail while current reads work.
The team needs evidence about those distinct promises.

## From the maintainer of public access

```text
       intended name -----+-------------------+
                          |                   |
                          v                   v
                    [ DNS owner ]     [ Certificate owner ]
                          ^                   |
         serving address -+                   v
                   [ Edge accepting traffic for that name ]
                                    |
                         selected serving endpoint
```

An operator can replace this entire group with an existing managed
endpoint if it keeps the [client promise](service.md), including stale
addresses, renewal and withdrawal. The database and release owners
should have no vendor-specific work to do as a result.

## From the maintainer of one record

```text
     authorized request + eligible address + current owned records
                                    |
                                    v
                        correct the difference
                                    |
                          re-read the provider
```

The [record owner](names.md) does not install applications. It needs a
trustworthy address and a choice of name it may maintain. Replacing the
source of that choice need not change how it repairs the record.

## Zoom out once more

Another team could use this service as its incident notebook. The whole
installation then contributes one behavior to another composition.

```text
     Monitor ---- incident ----> Team notebook ----> responder
```

If the notebook shares the failing infrastructure, it may be unavailable
precisely when needed. The new use introduces a failure the original
team never promised to survive. No existing participant becomes responsible
for that promise by being drawn inside a larger box.

[Walk from an accepted edit to a saved note](notes.md) or
[investigate a failure with no new edit](repair.md). Try to
[change where the boundaries fall](../../composition/regroup.md).
