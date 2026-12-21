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
  applications: [welcome, metrics]
  track:
    semver: minor
  interval: 12h
  mode: Automatic
```

This checks each Application against its own current version. A chart at `1.4.2` can advance to `1.5.0` while a chart at `3.1.0` stays within major version 3. A failed discovery for one target leaves the others eligible.

## Selection

All four fields are required. List distinct existing Applications. Each Application can appear in at most one policy across the collection. Use `Notify` for isolated Applications. Use a positive duration such as `10m` or `12h`. Changes to a policy, Application or Registry also trigger evaluation.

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

## Status

Compare `status.observedGeneration` with `metadata.generation`. Each entry in `status.applications` reports a status, reason and message alongside current and available versions and digests.

| Target status | Examples | What to check |
| --- | --- | --- |
| `True` | `UpToDate`, `UpdateAvailable`, `Published` | The policy completed its work for this target. `Published` confirms a Git change. Check the Application for deployment. |
| `False` | `RegistryUnapproved`, `ApplicationNotReady`, `EditorDenied` | Follow the target message to review registry approval, resolve a deployment failure or check editor grants. |
| `Unknown` | `ApplicationProgressing`, `WaitingForGit` | Check the Application or Flux rollout. The updater rechecks when declarations change. |
| `Unknown` | `ApprovalReadFailed`, `ApplicationUnknown`, `PublicationUnconfirmed` | An observation is missing or stale. For an unconfirmed publication, inspect remote main before retrying. |

The policy's `Ready` condition names the first target with a confirmed failure or blocker, then an unresolved target if there are no failures. This replaces the generic `UpdateBlocked` reason. Other targets continue independently. `Ready=True` with `Checked` means all target checks succeeded.

## Platform authority

For development builds, use `applications: [chomage]` with `track: {tag: main}`. The [Cluster](cluster.md) has two independent, default-off delegations.

- `spec.updater.platform` authorizes publishing the platform selection in Git.
- `spec.operator.selfUpdate` authorizes applying the Git-selected digest to the platform source.

When an `Automatic` policy includes `chomage`, both `chomage create registry` and `chomage create updatepolicy` ask about each missing grant separately. Press Enter to leave a grant disabled. Existing grants stay enabled. Review the Cluster changes alongside the policy in one Git diff. Declining the final review cancels the whole transaction.

Review these grants with `chomage --plan` and run `chomage` to establish or revoke live access. With only the first enabled, bootstrap must deploy a new pin. With only the second enabled, a manual Git change can deploy a new bundle. Ordinary policy edits need no bootstrap run after installation.

**Trust the updater and anyone who can change automatic policies.** Selecting a new artifact changes the code running in the target namespace. The updater submits only version and digest edits. In named groups, the editor enforces that limit through `applications/pin`. In the default group the updater holds general Application patch access. The editor also checks the caller's Application patch authority for every target when changing an automatic policy, including targets being removed.
