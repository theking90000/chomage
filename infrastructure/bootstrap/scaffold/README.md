# Create an instance

Protected initialization requires the pinned `talosctl` v1.14.8 binary. It generates native cluster secrets locally before any machine exists. Issuing the client profiles waits for the selected endpoint.

Run `bootstrap init workshop` from the directory in which you want to create a checkout. For an empty clone run `bootstrap init` inside it. The command refuses to overwrite an existing working tree or history.

The initial commit uses your configured Git author and committer. If either identity is missing, bootstrap uses `Chomage bootstrap <bootstrap@chomage.invalid>` for that role on this commit only. Your Git identity settings stay unchanged.

The CLI asks for a name, existing private Git remote, recovery method, optional dashboard writer and first publication. Passphrase protection is the interactive default. Use a unique passphrase of at least 16 characters, entered only at the private terminal prompt. The Git host, account access and initial clone remain external prerequisites.

For a protected instance the initial commit contains two YAML files with one or more resources each.

| Default filename | Resource | Contents |
|---|---|---|
| `cluster.yaml` | `Cluster` | Cluster name, repository URL and pinned component versions |
| `keys.yaml` | `Key` documents | One encrypted resource per identity, including the cluster signers and a password-protected recovery index |

Every resource has an `apiVersion`, `kind`, `metadata.name` and `spec`. Rename files, move them into directories or group documents with `---`. A resource is identified by its kind and name. The loader rejects duplicates, symlinks to YAML files, unknown fields and incomplete streams. The checkout needs no framework files. See [the combined example](../../../examples/chomage.yaml).

## Git access

Use a private empty repository. The CLI accepts HTTPS and SSH clone URLs. For example, `git@forge.example.org:team/workshop.git` becomes `ssh://git@forge.example.org/team/workshop.git` for the controller. A nonstandard port requires an explicit SSH URL. A custom Git host requires an independently verified Ed25519 host public key. GitHub's [published key](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/githubs-ssh-key-fingerprints) is built in.

Add each public key printed by the CLI to its intended destination. You can also find these under `spec.publicKey` in the corresponding [Key documents](../../../docs/resources/key.md).

| Key | Destination |
|---|---|
| `machine` | Provider SSH field for the initial Debian account |
| `flux` | Read access to the private repository |
| `publisher` | Write access to the same repository for bootstrap |
| `dashboard` | Separate optional repository writer for web edits |

The Git origin keeps its supplied URL. The initializer sets the upstream of `main` to `origin/main` even with `--no-push`. Git may indicate a missing upstream until a fetch or push creates the tracking ref. Ordinary Git commands use your normal Git credentials. Bootstrap uses the dedicated publisher and verifies publication independently as the Flux reader.

The managed first push checks that the remote is empty and that the required keys work. If the optional dashboard writer was requested, it also checks the receive-pack handshake. An interrupted or deferred publication can resume with `bootstrap init --resume` in the unchanged initial checkout. No force pushes, provider API calls or remote permission changes are made. Git cannot establish a host's privacy settings.

`--operator-git` uses preconfigured operator Git credentials for the initial push and omits the dedicated publisher. `--non-interactive` skips questions and defaults to no recovery or publication unless selected. Password input still requires a private terminal or the private descriptor selected by `CHOMAGE_PASSPHRASE_FD`. The unprotected mode is a draft for evaluation and has no Key resources.

## Check the result

Run `bootstrap --validate` and `bootstrap recovery check` inside the instance. The first checks the public resources and encrypted envelope. The second opens the envelope, verifies every credential and its public counterpart and reports which roles are covered. A fresh instance contains no pre-existing Kubernetes or Talos credentials. The [recovery guide](../../../docs/recovery.md) explains the distinction between an initial identity and a bound platform.
