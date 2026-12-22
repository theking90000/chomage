# See what needs to change

```sh
chomage --plan
```

Use a clean checkout of `main` that matches the published revision. To check uncommitted edits, use [`chomage --validate`](validate.md).

The CLI compares your declarations with what it observes on the machines and in the cluster, without applying changes.

During installation, the plan can stop at the next prerequisite. For example, if it asks you to verify Debian on `beacon`, the next step is [installation](install.md#install-talos). The CLI inspects the host over SSH and asks for your approval before erasing the system disk.

## Read the report

| Result | What to do |
| --- | --- |
| `DRIFT` | Review the difference. Run [`chomage`](reconcile.md) to apply a privileged change. |
| `PENDING` | Give the operation time to finish, then check again. |
| `BLOCKED`, `FAILED` or `UNKNOWN` | [Investigate the reported cause](diagnose.md) before proceeding. |

Use `-v` to follow the checks as they run or `-vv` for details about individual resources. Use `--json` to read the report from a script.

In the JSON report, `nodes[].ready` describes Kubernetes readiness and `nodes[].healthy` describes Talos health. A value of `null` means the CLI couldn’t establish the result. A value of `false` means the check found a problem.

When available, `delivery.components` lists the last observed state of each [platform component](diagnose.md#chomage-is-still-updating) and the reason it’s waiting or failed.

`delivery.applications` counts applications by status. Its `details` list explains which applications aren’t ready. These results are independent of the platform exit code.

| Exit code | Meaning |
| --- | --- |
| `0` | The platform checks passed. Check [application status](kubectl.md#check-an-application) separately. |
| `1` | The command couldn’t complete. |
| `2` | Work remains or a prerequisite is missing. |
| `3` | The plan reports a blocker. |

## Try an offline comparison

From the Chomage source repository, you can compare a [historical test fixture](../../tests/fixtures/offline/chomage.yaml) with synthetic observations. For a new instance, use the [current resource examples](../resources/README.md).

```sh
chomage --config tests/fixtures/offline/chomage.yaml --offline tests/fixtures/offline/observed.json
```
