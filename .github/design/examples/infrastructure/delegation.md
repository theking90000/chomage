# Delegating work without delegating everything

[Design](../../README.md) / [Infrastructure example](README.md) / Scope of action

A team wants the DNS records for `notes` maintained while its original
workstation is off. The receiving agent needs enough access to perform
that job on the expected records. It need not become a general allocator
of permissions.

```text
  Operator approves one zone and source
                   |
                   v
     Assignment of DNS responsibility
          /                    \
         v                      v
  Read selected intent      Change owned records
  and current endpoints     using a limited account
```

## Separate three independent powers

| Power | Example | Witness that the limit holds |
|---|---|---|
| Observe | Read the published endpoint | The agent can obtain the correct address without reading the recovery material. |
| Act | Maintain the requested record | A permitted change works and a neighboring protected record stays beyond its control. |
| Delegate | Choose another holder of the writer credential | The ordinary DNS worker cannot change recipient bindings or publish its own replacement workload. |

A consumer might need only one operation. An existing owner can accept
a constrained service request and perform the permitted effect without
disclosing a reusable credential. Verify both the originating request
and the actual executor's powers.

## Hold the assignment constant

Run the same decision on two hosts. Give both the same approved name,
provider access and evidence about the caller. The permitted change is
the same. Now take the provider token away from one. That instance can
still explain the intended correction but cannot perform it directly.
Give it access to an intermediary that accepts arbitrary zone edits and
the lost power has returned indirectly.

Missing private material can enforce a useful limit only if no other
available route supplies the same power. Check [the paths of influence](indirect-access.md)
before relying on that separation.

## What must be established before transferring work?

- **Scope.** Identify the real external account, owned targets, allowed
  effect and permitted source of intent. Bound indirect control as well.
- **Access.** Establish the new agent's identity and only the independent
  access it needs. Keep the means of replacing or revoking that access
  outside its control.
- **Exclusion.** Establish when the previous agent loses the ability to
  compete. A process disappearing from a dashboard does not fence it.
- **Proof.** Observe the new agent operating with its assigned inputs
  while the previous environment is unavailable.

If the provider can issue only an account with wider authority, the
deployment has a real choice. Entrust the holder with the full effect,
provide a narrower operation through a trusted owner, or leave the request
blocked. Changing the label on a credential cannot restrict its use.

## A case that would justify more machinery

Suppose an allocator must grant future, independently verified workloads
a subset of its own rights and every downstream grant must lapse when the
allocator loses authority. That introduces a real delegation lifecycle.
Identify the trusted issuers, required facts, active paths and revocation
behavior before choosing a representation. The simpler task of assigning
a DNS job alone does not establish that requirement.

See [indirect access](indirect-access.md) and [actual rights](access.md).
