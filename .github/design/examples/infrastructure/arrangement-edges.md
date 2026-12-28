# The interactions that make this installation work

[Design](../../README.md) / [Infrastructure example](README.md) / [One arrangement](arrangement.md)

Open the proposed installation at its boundaries. Each row says what a
consumer can rely on, which participant supplies it and what remains the
consumer's own decision.

## Establish usable capacity

```text
      machine selection ---------+
      complete peer views -------+
      intended membership -------+---> host configuration owner
      independent host evidence -+             |         ^
                                               v         |
                                          verified target
```

| Producer and consumer | What crosses the boundary | What the consumer still decides |
|---|---|---|
| Source publisher to host owner | Selected machine, role, image and references | Verify physical identity, permissions and safe differences. |
| Network planner to host owner | Complete current view for each selected member | Apply only owned settings while preserving access. |
| Custody owner to authorized client | Specific restricted use or selected material | Verify the actual peer before acting and observe the resulting effect. |
| Target to membership owner | Independently authenticated member and service observations | Compare the intended membership and detect an unsafe replacement. |

Machine selection does not authorize contact. A host configuration already
includes the chosen role. A competing standalone installation request
would leave the final condition ambiguous.

## Operate without the first computer

```text
    selected publication assignment
                  |
         independent reader ----> target requests
                                        |
            +---------------------------+------------------+
            v                           v                  v
      release owner              credential owner    endpoint owner
            |                           |                  ^
            v                           v                  |
       workload <---------------- native binding           |
            +-------------------- serving instance --------+
            |
            +-----> database -----> backup owner -----> retained copy

       endpoint owner ----- serving address ---------> DNS owner
```

| Producer and consumer | What crosses the boundary | What the consumer still decides |
|---|---|---|
| Capacity owner to target supervisor | Assigned publisher release, identity and permitted scope | Maintain the permitted instance and reject an unapproved replacement. |
| Repository to independent reader | Authenticated selection for the target | Verify the complete inputs needed by each request and publish owned fields. |
| Secret owner to `notes` | The selected `notes-db.password` binding | The application authenticates to the intended database. |
| Workload and endpoint owners to public access owners | An eligible serving endpoint and intended name | Verify the actual route, name and certificate within each owner's scope. |
| Database owner to backup owner | A consistent export of `team-notes` | Verify retention outside both machines and a usable recovery point. |

The membership owner needs no database password. The DNS writer needs
no installer credential. The repository reader needs no authority to
replace its own limits. Verify those absences at the actual boundaries.
An execution diagram alone cannot establish them.
