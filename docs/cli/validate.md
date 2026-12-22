# Check your YAML before committing

```sh
chomage --validate
```

Chomage checks the declarations in your working directory together, including changes you haven’t committed. It reads `.yaml` files in subdirectories and recognizes multiple documents separated by `---`.

For example, if you rename a [Machine](../resources/core/machine.md), the check catches a [ClusterMember](../resources/core/cluster-member.md) that still refers to its old name.

Validation runs offline without your master password. A new instance can pass before you’ve declared a control plane. Use [`chomage --plan`](plan.md) to see what you still need for installation.

To check another directory, use `chomage --config ./workshop --validate`. For a machine-readable result, add `--json`.
