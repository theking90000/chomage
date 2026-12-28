# Reconsider the earlier proposals

[Design](../../README.md) / [Infrastructure example](README.md)

An existing contract explains how something could work. In a new design
there is a prior question. Which required behavior would disappear if
that contract were removed?

```text
   Same operator observation     same failure     same limits
                 |                    |                |
                 +--------------------+----------------+
                                      |
                         try the smaller arrangement
                                      |
                    what could the team no longer do?
```

Use the [same test](../team.md) for all proposed replacements. The
following links preserve the earlier proposals for comparison. These
design experiments do not authorize a change to an implemented contract.

## Try changing how work runs

The [Base hypothesis](../../../base.md) and the existing execution rules
describe one arrangement. [Remove the shared runtime](execution.md).
The need for independent observation can survive that removal. A bounded
session with cooperative tools gives a more specific reason to discuss a
common invocation.

## Try changing how access is decided

- [Authorization](../../../authorization.md) can describe delegated
  authority over future work. [Test the decisions separately](policy.md)
  before choosing the resources.
- [Capabilities](../../../kubernetes-capabilities.md) can describe an
  operation. [RBAC](../../../kubernetes-rbac.md) can materialize it.
  Neither alone supplies the [complete set of requested rights](access.md).
- [Credentials](../../../credentials.md) includes delivery to a running
  process. Try [direct recipients or an existing custodian](custody.md).
  [Cryptography](../../../cryptography.md) describes one way to protect
  private operations. Check which [holders and issuers](identity.md) the
  chosen arrangement actually needs.

## Try changing the machinery under an application

- [Machine](../../../machine.md) is a declaration with a definition owner.
  An existing inventory could supply a selection. Neither selection
  establishes [continuity of the physical target](first-contact.md).
- [Network](../../../network.md) can derive peer views. Try an existing
  management route before requiring [two private members](private-network.md).
  Deriving a view and reaching a host are separate outcomes.
- The [Talos library](../../../talos.md) performs native operations.
  [Standalone enrollment](../../../talos-enrollment.md) proposes an owner of
  a particular installation. A [cluster member](cluster.md) may need a
  different effective configuration from the outset. Two owners cannot
  both enforce conflicting final states.

The [comparison with existing tools](../native/comparison.md) identifies
the specific evidence that could justify an added participant. Use earlier
implementation guides only within the scope of the corresponding choice.
