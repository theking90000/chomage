# Private GitOps delivery

A single `chomage.yaml` describes the cluster and the applications. From a checked-out source branch, commit the configuration and run `bootstrap`. The source branch remains under the operator's control. Bootstrap publishes only generated files to the configured delivery branch. Back up or push the source branch independently.

```yaml
# Add hostname to the appropriate machine from examples/chomage.yaml.
# It must match Talos and the Kubernetes node name and hostname label.
gitops:
  repository: ssh://git@git.example.org/group/instance.git
  branch: generated/applications
  syncNamespace: instance-sync
  workloadNamespace: instance-apps
services:
  welcome:
    kind: http
    machine: beacon
    message: Hello from the private service
```

The HTTP module exposes a ClusterIP service with an internal page. It runs one non-root pod with a read-only filesystem, no service account token and a 16 MiB request. The control-plane toleration is emitted only for explicit placement. The default pinned image is a multiarchitecture BusyBox index. The current live grant allows only that tested image.

## Initial trust

The two Flux controllers and their CRDs must already be healthy. They must watch the sync namespace. Configure one read-only SSH deploy key for the private instance repository, separate from the operator's push identity. Verify the Git SSH host key from an independent official source. For GitHub see [deploy keys](https://docs.github.com/en/authentication/connecting-to-github-with-ssh/managing-deploy-keys) and [host fingerprints](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/githubs-ssh-key-fingerprints).

Create a private profile directory `$XDG_CONFIG_HOME/chomage/<cluster.name>/` (defaults under `~/.config`), mode 0700. Store these three files mode 0600, outside Git.

- `flux` holds the dedicated OpenSSH private deploy key.
- `known_hosts` contains one pinned Ed25519 host entry, without a comment.
- `delivery.json` is a time-limited local authorization. Values are compared to validated configuration and observed identity. Set a real expiry in the future and hash the exact host key file, including its final newline.

```json
{
  "expires": "2026-01-01T00:00:00Z",
  "systemUID": "9d1c26df-b04f-4e16-adf5-5bcfaf045d1f",
  "repository": "ssh://git@git.example.org/group/instance.git",
  "branch": "generated/applications",
  "syncNamespace": "instance-sync",
  "workloadNamespace": "instance-apps",
  "hostKeysSHA256": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "maxHTTP": 1,
  "machineUUID": "59e927e5-2450-46c9-8682-07af5d6e0fd8"
}
```

This example is deliberately expired. An expired or missing authorization blocks delivery. It has no effect on existing autonomous Flux reconciliation. Review ongoing access and revoke credentials explicitly when retiring an instance.

## Ownership and rollback

`bootstrap --render` shows application YAML locally. `bootstrap --plan` verifies live state and reports proposed actions without pushing or writing to Kubernetes. The Git origin must match the configured SSH URL or its HTTPS equivalent. Commit the root file before delivery. No force pushes, checkouts, index changes or implicit removal of applications. A changed remote tip requires another observation. The generated tree includes its namespace, service inventory and SHA-256 digest for integrity checks.

Bootstrap creates two restricted namespaces, a ServiceAccount, Role and RoleBinding, one immutable SSH Secret, a GitRepository and a Kustomization. The Secret goes directly to kubectl on stdin. The app reconciler can manage ConfigMaps, Services and Deployments only in the workload namespace. Never place secrets or privileged service accounts there. The controller reads the Git branch every minute. A delivery must match both controller revisions, current generations, inventory and real HTTP responses through the API proxy. Bootstrap does not manage application objects directly.

Change a message, commit and run `bootstrap`. To remove the last HTTP service, commit `services: {}` and `retireServices: [welcome]`. Bootstrap verifies pruning of its Deployment, Service and ConfigMap. Keep the inventory ConfigMap to represent an empty application set. Revert with a new source commit and run the same command.

After interruption, inspect `--plan` and rerun. Foreign objects, ownership conflicts, changed SSH data or redirected bindings block application. Repair of existing objects is limited to sync timing fields owned by the bootstrap manager. The implementation uses atomic tests of UID and resourceVersion before replacing those fields. Creation of missing owned bindings is supported. A Kustomization deletion uses the Orphan policy. For full teardown, retire applications first, check for foreign objects and persistent data, then remove the dedicated resources under explicit authorization and revoke the deploy key. Never delete a namespace solely on its name.

## Validation

`go test ./integrations/flux/delivery ./applications/flux` uses private temporary Git repositories and synthetic credentials. Only with separate permission for a disposable HTTP test, run `tests/flux_drift.py` from the instance checkout using the absolute script path, `--bootstrap /path/to/bootstrap --approved-canary welcome` and the selected profiles. It changes one ConfigMap using UID and version checks, then waits for automatic correction. It never forces a Flux refresh.
