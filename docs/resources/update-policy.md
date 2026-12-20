# UpdatePolicy

An UpdatePolicy selects releases for one or more [Applications](application.md). Without a policy the updater leaves the Git pin alone. Add a YAML document anywhere in the instance or run `chomage create updatepolicy`. The CLI suggests `Notify` and `12h`.

When `chomage create registry` selects the first Chomage release, it offers to create an UpdatePolicy for `Application/chomage` in the same review. Press Enter to skip it. Choosing `Automatic` also offers [platform delegation](#platform-authority).

The CLI and editor append a new single-target policy to its Application's YAML file when it fits. A shared policy gets a separate file. Editing the target list leaves the policy in place.

```yaml
apiVersion: chomage.dev/v1
kind: UpdatePolicy
metadata:
  name: stable-apps
spec:
  applications: [welcome, console]
  track:
    semver: minor
  interval: 12h
  mode: Automatic
```

This checks each Application against its own current version. A chart at `1.4.2` can advance to `1.5.0` while a chart at `3.1.0` stays within major version 3. A failed discovery for one target leaves the others eligible.

## Selection

All four fields are required. List distinct existing Applications. Each Application can appear in at most one policy across the collection. Use a positive duration such as `10m` or `12h`. Changes to a policy, Application or Registry also trigger evaluation.

Choose exactly one track.

| Track | Eligible artifact |
| --- | --- |
| `semver: patch` | Highest stable version in the current major and minor |
| `semver: minor` | Highest stable version in the current major |
| `semver: stable` | Highest stable version across all majors |
| `semver: "1.x"` or `semver: ">=1.4.0 <2.0.0"` | Highest stable version satisfying the range |
| `tag: main` | Artifact currently selected by this OCI tag, including new digests of the same version |

Neither track automatically downgrades the semantic version. Stable selection refuses to replace an existing pin with different content for the same version. A moving tag follows the publisher's choice. A changed digest alone cannot establish build order, so retargeting the tag to an older build of the same version can roll it back.

## Publication and recovery

`Notify` reports discoveries in Kubernetes. `Automatic` requires the target Application to be ready at its current generation before publishing. The updater verifies registry approval, reads the candidate version from the Helm OCI config or platform manifest and checks the platform bundle layout. It asks the [editor](../../applications/chomage/editor/) for a preview against current Git, checks the exact change and submits one transaction per eligible target. The editor needs its registered Git writer. The updater never receives a Git key.

The transaction sets `spec.version` and `spec.digest` together. Adoption of an eligible version-only declaration can add a digest without changing the version. An unchanged pin creates no commit. Flux and the Application controller deploy the resulting selection. To pause automation or roll back, remove the target or switch to `Notify` in the same commit as the desired pin. Deleting the policy preserves all pins.

```sh
chomage kubectl -n chomage-apps describe updatepolicy stable-apps
chomage kubectl -n chomage-apps describe application welcome
```

Check `status.observedGeneration` and `status.applications` for current and available versions, digests and reasons. `Published` confirms a Git change. Check Application readiness for deployment. `RegistryUnapproved` requires checking bootstrap registry approval. `ApplicationNotReady` waits for delivery. For `PublicationUnconfirmed`, inspect remote main. Each retry starts with fresh observations.

## Platform authority

For development builds, use `applications: [chomage]` with `track: {tag: main}`. The [Cluster](cluster.md) has two independent, default-off delegations.

- `spec.updater.platform` authorizes publishing the platform selection in Git.
- `spec.operator.selfUpdate` authorizes applying the Git-selected digest to the platform source.

When an `Automatic` policy includes `chomage`, both `chomage create registry` and `chomage create updatepolicy` ask about each missing grant separately. Press Enter to leave a grant disabled. Existing grants stay enabled. Review the Cluster changes alongside the policy in one Git diff. Declining the final review cancels the whole transaction.

Review these grants with `chomage --plan` and run `chomage` to establish or revoke live access. With only the first enabled, bootstrap must deploy a new pin. With only the second enabled, a manual Git change can deploy a new bundle. Ordinary policy edits need no bootstrap run after installation.

**Trust the updater and anyone who can edit update policies.** Bootstrap grants the updater general Application patch access through the editor, including package and values. The updater limits its own edits to version and digest. Policy membership controls its behavior, while live editor grants define its authority. There is no per-target Permission to maintain.
