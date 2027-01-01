# Auto Updater

Auto Updater keeps the OCI **chart digest** of each opted-in
[Package](../resources/packages.chomage.dev/package.md) in Git aligned with a
registry tag or a SemVer constraint. The chart determines which container
images run. Packages without a policy keep their pins.

Configure [Git Editor](git-editor.md) for the branch GitSync watches. Restrict its network access to trusted clients. Auto Updater needs Flux image reflection and write access through Git Editor.

## Installation

```sh
chomage add auto-updater
```

Use the [official repository and chart digest](README.md#declare-a-package-in-yaml) for the YAML alternative.

```yaml package
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: auto-updater
spec:
  repositoryRef: {name: official}
  chart: auto-updater
  digest: "sha256:<64 hexadecimal characters>"
  values:
    policies:
      rolling:
        tag: main
        interval: 1h
```

## Package values

`spec.values.editorURL` defaults to `http://git-editor`. Each entry in `policies` defines a named selection rule. For example, a registry with version tags can use `stable: {semver: "^1.0.0", interval: 12h}`.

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

The updater checks Flux every minute. When the digest changes it rechecks the
Package, Repository and policy at one Git revision, then submits a digest-only
edit. Check the branch for the commit and let GitSync apply it. If Git already
contains the new digest, the updater waits. On a conflict or an unconfirmed
push it reads the branch again on a later pass. If it keeps waiting, compare
the live declarations with the branch configured in Git Editor.

## Stop updates

Remove the policy annotation in Git. Once GitSync applies the change, Auto
Updater removes its ImagePolicy and ImageRepository and leaves the digest
pinned. Before uninstalling, opt out all packages and verify cleanup.
