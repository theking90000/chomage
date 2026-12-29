# Auto Updater

Auto Updater keeps the OCI **chart digest** of each opted-in
[Package](../resources/packages.chomage.dev/package.md) in Git aligned with a
registry tag or a SemVer constraint. The chart determines which container
images run. Packages without a policy keep their pins.

## Install

1. Upgrade the Chomage operator to a release that includes Flux's
   `image-reflector-controller`. Check with
   `kubectl -n flux-system get deployment image-reflector-controller`.
2. Configure [Git Editor](git-editor.md) for the branch GitSync watches.
   Restrict network access to trusted clients, including Auto Updater.
   Anyone who can reach Git Editor can read and publish edits. Auto Updater
   uses its HTTP API without a Git key.
3. From your infrastructure checkout, run `chomage add auto-updater`.
   Choose the chart repository and tag, then enter a policy name, selector
   and interval. Repeat for other policies. Review the local commit and push.
   Use `chomage doctor` to check policy references.

The equivalent declaration below assumes an existing Repository named
`official`. Replace the placeholder with the published chart manifest digest.

```yaml
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: auto-updater
spec:
  repositoryRef:
    name: official
  chart: auto-updater
  digest: "sha256:<64 hexadecimal characters>"
  values:
    editorURL: http://git-editor
    policies:
      rolling:
        tag: main
        interval: 1h
      stable:
        semver: "^1.0.0"
        interval: 12h
```

Install one updater in `chomage-system`. The default editor URL assumes the
standard Git Editor Service in the same namespace. Store policies directly
in this Package's Git declaration so the updater can verify them before writing.

## Opt in

Add this annotation to an existing Package in Git, preserving its spec.

```yaml
metadata:
  name: git-editor
  annotations:
    updater.chomage.dev/policy: rolling
```

Use a lowercase DNS name for each policy. Set an interval of at least one
minute using hours, minutes or seconds. Choose exactly one selector.

- `tag` follows a literal tag, including changes to its digest. Use `main`
  for Chomage charts. A tag such as `latest` must exist in the registry.
- `semver` follows the highest matching registry tag. Use `"1.2.3"` for
  one version or `"^1.0.0"` for stable 1.x releases. The official Chomage
  pipeline publishes commit tags and `main`, so use ranges only with
  registries that publish version tags.

**Selection can roll back a package.** A moved tag, a narrower range or a
removed release can select an older digest. Remove the annotation before
making a manual pin permanent.

## Verify and troubleshoot

```sh
kubectl -n chomage-system get imagerepositories,imagepolicies
kubectl -n chomage-system logs deployment/auto-updater
kubectl get package git-editor -o yaml
```

Look for `update-<package UID>` in both Flux lists. Check the Ready conditions
and the ImagePolicy's `status.latestRef`. For private charts, check the
Repository's registry credentials in `chomage-system`. The updater references
the pull Secret without reading its contents.

The updater checks Flux every minute. When the digest changes it rechecks the
Package, Repository and policy at one Git revision, then submits a digest-only
edit. Check the branch for the commit and let GitSync apply it. If Git already
contains the new digest, the updater waits. On a conflict or an unconfirmed
push it reads the branch again on a later pass. If it keeps waiting, compare
the live declarations with the branch configured in Git Editor.

## Stop updates

Remove the policy annotation in Git. Once GitSync applies the change, Auto
Updater removes its ImagePolicy and ImageRepository and leaves the digest
pinned. Before uninstalling, opt out all packages and verify cleanup. GitSync
has pruning disabled, so verify the live resources when removing declarations.
