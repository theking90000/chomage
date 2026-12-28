# Two views of the same system

[Design](../../README.md) / [Infrastructure example](README.md) / Composition

A composition can maintain a condition just as a single agent can.
Its public promise must be verifiable from outside. Inside, explain two
different structures.

## Who establishes the environment?

One possible arrangement of four ordinary agents is shown below. Indentation
means that a parent maintains the conditions for a child to participate.

```text
  Resources
    |
    +-- Group
          |
          +-- YAML publisher
          +-- Machine
```

Resources provides access to an API. Group gives both children the agreed
environment and lets each make progress. Machine maintains a definition.
The publisher has an independently supplied source of declarations.
Resources and Group need no knowledge of the Machine schema.

A distribution selects a starting arrangement. Replacing the source,
splitting the group or supplying an already available API are composition
choices. A parent has responsibility for the lifetime of the services it
starts. It receives no automatic permission to operate on a child's target.

## Which observations connect the agents?

In the same example, the arrows show writers and readers of public state.

```text
  Machine ---- maintains ----> Machine definition
                                     |
                          API serves this kind
                                     |
                                     v
  Source --------------------> YAML publisher
                                     |
                                  publishes
                                     v
                               Machine "beacon"
```

These agents share domain data through Resources. There is no call from
Machine to the publisher. A future consumer of `beacon` can observe the
declaration without changing either agent.

### Try both orders

| First observation | Next useful change | Stable result |
|---|---|---|
| The publisher cannot discover Machine | Machine establishes the definition. A fresh pass discovers it. | The API serves the intended declaration. |
| Machine establishes the definition first | The publisher can validate and publish as soon as the API serves the kind. | The same declaration is served. |
| Either stops after writing | Another pass reads the definition and declaration that actually exist. | Matching objects remain untouched. |

If the source also contains an independent, supported kind, publication
of that kind can continue while Machine is unavailable. Establish
[independence of the affected scopes](partial.md) first. A missing kind
cannot justify erasing earlier declarations.

## Compose again

```text
  Observer of the composition             Inside the composition

  "Can I read the intended Machine?"      Definition served?
                |                         Source complete?
                +--- one outcome <------- Declaration matches?
```

The outside promise is deliberately narrow. It says nothing about a
physical host being provisioned. That would require a separate effect,
observations and an owner. Before adding one, apply the
[deletion test](deletion-test.md).

Existing tools can participate through their public contracts. A controller
maintained by another project does not have to implement a Chomage interface.
A new adapter needs an observable gap between contracts to justify its cost.
