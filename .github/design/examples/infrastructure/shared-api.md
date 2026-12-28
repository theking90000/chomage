# Two applications need the same extension

[Design](../../README.md) / [Infrastructure example](README.md) / [Extensions](extensions.md)

Both `notes` and `inventory` request a weekly report through the same
extension. The team has authorized a shared controller to maintain the
reports with appropriately isolated access. Each application has a
separate release and dataset.

```text
                         +---- shared report API ----+
   notes release ------->| report for notes          |---+
                         |                           |   +--> controller
   inventory release --->| report for inventory      |---+
                         +---------------------------+
```

## Install the second application first

Give the shared definition and controller one owner independently of
which release happens to arrive first. A platform team can select an
existing installation for both. If the team wants automatic installation
on first demand, its chosen owner must be able to observe the requirements
before report instances exist.

The applications can maintain their own requests through the native API.
Each gets access to its own result. A controller that reads both datasets
has power over both. If that is unacceptable, try separate restricted
controllers where the extension supports them. Separating processes
alone does not partition their actual access.

## Try changes in both orders

| Change | Shared responsibility | What should still work? |
|---|---|---|
| Remove `notes` | Keep the controller and definition while `inventory` needs them. Preserve retained reports. | The next inventory report |
| Introduce a version only `notes` requires | Establish whether the old and new consumers can coexist before changing the shared API. | The original interface until a safe transition |
| Revoke the notes reader | End that access without removing an independent justification. Check the controller's remaining powers. | Authorized inventory reads |
| Lose visibility of inventory requests | Withhold cleanup that requires a complete consumer set. | Independent corrections for known scopes |
| Remove the final application | Check retained outputs, pending cleanup and other users before retiring any shared part. | The ability to recover protected data |

If one release's normal uninstall would remove the shared definition,
the arrangement fails the first row. If two incompatible controller
versions must each own every report, ordinary independent upgrades are
also impossible. Separate the affected targets, agree a compatible
version or withhold the conflicting request.

[Try mixing old and new choices](../../composition/independence.md)
to find the smallest operation that requires agreement.
