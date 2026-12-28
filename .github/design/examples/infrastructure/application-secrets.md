# Give an ordinary application the input it expects

[Design](../../README.md) / [Infrastructure example](README.md) / Secret consumption

The `notes` chart accepts a Kubernetes Secret named `notes-db` with a
`password` entry. The application cannot open a Chomage Key. The existence
of a sealed declaration alone leaves a real condition unsatisfied.

```text
  Declared binding                       Release configuration
  selected version -> notes-db.password      existing Secret = notes-db
          |                                            |
          v                                            v
  One credential owner ----> Native Secret <---- Workload references
                                    |
                                    v
                      Application authenticates to database
```

The binding describes a source, an exact destination, the entries to
provide, and the intended consumers. These are requirements for a
public contract. They need no new kind if the selected tools already
express them.

## Choose one writer

| Available contract | Owner of the last step |
|---|---|
| Application can authenticate directly to its provider | Workload uses its assigned identity |
| Application accepts a provider-managed mount | The selected integration maintains the mount |
| Application requires a Kubernetes Secret | One native secret controller or a narrowly scoped reconciler maintains its owned entries |
| Chart accepts only plaintext embedded in release values | Review all holders, stored copies and logs before deciding whether the integration is acceptable |

Prefer an existing upstream interface. An unmodified application may
still require a small declaration describing how to connect its inputs.
The chart cannot also generate or rewrite the same owned entry.

## What must converge?

Verify the source and destination scope, credential version, workload
assignment, and all effective readers before publishing plaintext. An
actor who can change the workload to read the Secret is an effective
holder. Restrict its actual powers accordingly.

Compare inside the trusted boundary. A protected version marker can
identify the desired version. If data can change without invalidating
the marker, the marker cannot prove equality. Verify the actual protected
value or use an integrity guarantee that covers it. Never publish the
value or a guessable password digest as status.

Observe three separate outcomes.

1. The native interface contains the intended version.
2. The workload has consumed that version, including any required restart.
3. The provider accepts the expected account for the intended operation.

The owner of each observation reports only what it can verify. The
first success cannot establish the third. If source evidence disappears,
do not automatically empty the destination, issue a replacement or switch
to another source. Enforce any independently established revocation.

**Open.** Select the actual binding owner for each distribution and
demonstrate a safe [rotation](credential-rotation.md) with its consumer.
