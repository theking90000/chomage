# CLI reference

Run `chomage --help` for the installed integrations. Interactive helpers propose local commits. Review any separate requests to register credentials, create a remote or push changes. With piped input, register keys and publish separately.

## Repository commands

| Command | Effect |
| --- | --- |
| `chomage init` | Initialize a [cluster repository](setup.md) and optionally declare the first control plane and operator. |
| `chomage machine add` | Declare a [machine](machines.md), network membership and enrollment. |
| `chomage identity create` | Generate a passphrase-protected identity. |
| `chomage credential add` | Encrypt a file for selected [recipients](credentials.md). |
| `chomage add operator` | Declare the operator. Also available as `chomage operator add`. |
| `chomage git sync` | Set up or repair read-only [Git synchronization](init-example.md#sync-from-git). |
| `chomage add NAME` | Configure an [application](applications/README.md). Some helpers also configure resources on subsequent runs. |
| `chomage add sso` | Declare [Pocket ID single sign-on](applications/sso/README.md) and select or generate its encryption Credential. |
| `chomage add grafana` | Install [Grafana](applications/grafana/README.md) with persistent storage, an encryption Credential and SSO, local passwords or both. |
| `chomage storage pool add` | Declare [system storage or a partition](storage.md). |
| `chomage storage class add` | Offer a pool through a local storage class. |
| `chomage storage portable-class add` | Define a portable class for matching pools. |
| `chomage doctor` | Check Git, GitHub and declared integrations. |

## Offline exports

[Protect the output](access.md) of all three commands. They read committed `HEAD`.

| Command | Options |
| --- | --- |
| `chomage export wireguard` | `--member NAME` selects a member instead of the cluster's access member. |
| `chomage export kubeconfig` | `--duration 7d` sets the Kubernetes admin certificate lifetime. |
| `chomage export talosconfig` | `--duration 7d` sets the Talos admin certificate lifetime. |

Use whole days or a duration such as `30m`. Both certificates default to seven days.

## Workstation reconciliation

`chomage-k8s [-dir DIRECTORY] [-commit REVISION] [-v]` applies a committed configuration. It defaults to the current directory and `HEAD`. A Git reference or commit hash selects another revision. `-v` enables debug logging.

**This command makes live changes.** [Installation](machines.md) requires approval to erase a disk. A run has a 15-minute timeout. Exit code 0 reports `Converged`, 1 indicates an execution error and 2 can indicate an unsettled result or invalid flags. Review the reported condition before retrying.
