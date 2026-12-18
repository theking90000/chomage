# Talos release catalogue

`Select("v1.14.8", arch)` returns the [reviewed pins](release.go) for Linux `amd64` and `arm64`. Other versions and architectures fail closed. No version lookup or tag resolution occurs during bootstrap.

## Boot assets

On 2026-12-18, the [immutable release record](https://api.github.com/repos/siderolabs/talos/releases/tags/v1.14.8) for [Talos v1.14.8](https://github.com/siderolabs/talos/releases/tag/v1.14.8) reported release ID `475060468`. The 2,298-byte [published SHA-256 manifest](https://github.com/siderolabs/talos/releases/download/v1.14.8/sha256sum.txt) hashed to `5afe7f28406ccf70f1ed667b4eabdee26b88a8ceb2a5c27a4e382e479bee691f`, matching the release metadata. Each of its four selected checksums matched the corresponding GitHub asset digest. On 2026-12-18 the product downloader retrieved all four complete assets anonymously. Each matched its pinned size and SHA-256 both during download and when reopened from the offline cache. None was executed.

| Architecture | Kernel | Bytes | Initramfs | Bytes |
| --- | --- | ---: | --- | ---: |
| amd64 | `vmlinuz-amd64` | 19,374,592 | `initramfs-amd64.xz` | 96,710,144 |
| arm64 | `vmlinuz-arm64` | 19,227,136 | `initramfs-arm64.xz` | 86,896,653 |

## Installer metadata

[Talos v1.14 moved installer publishing to Image Factory](https://github.com/siderolabs/talos/releases/tag/v1.14.0). The [tagged Talos source](https://github.com/siderolabs/talos/blob/v1.14.8/pkg/images/images.go#L21-L22) and the [Image Factory API](https://github.com/siderolabs/image-factory/blob/main/docs/api.md) identify the same empty schematic. The catalogue uses the metal installer for this schematic.

The [v1.14.8 OCI index](https://factory.talos.dev/v2/metal-installer/376567988ad370138ad8b2698212367b8edcb69b5fd68c80be1f2ec7d603b4ba/manifests/v1.14.8) was 639 bytes. Anonymous manifest reads by digest reproduced its SHA-256 and the two 594-byte Linux platform manifest digests. `Release.Installer` selects the platform manifest and `Release.InstallerIndex` retains the multi-platform reference. These are metadata only. The package does not pull image layers.

## Integrity and cache behavior

The pins establish byte integrity against the reviewed catalogue. The GitHub checksums and release record share an upstream trust domain. This package does not authenticate publisher signatures, verify build provenance or establish whether a release is suitable for a machine.

- `Fetch(ctx, cacheDir, asset)` rehashes existing bytes. A missing file triggers an anonymous HTTPS request with a five-minute limit. Only one GitHub release CDN redirect for the Talos repository is allowed. The transfer is bounded by the pinned size plus one byte for overflow detection.
- The cache stores non-executable files at `<cacheDir>/v1.14.8/<asset.Name>`. It rejects symlinks, hard-linked files and group- or world-writable cache entries. Linux atomic publication refuses to replace an existing path. A concurrent winner is independently verified.
- `Open(ctx, cacheDir, asset)` operates offline and returns the verified file rewound to offset zero. Close it after use. Corrupt or unsafe entries are preserved for review. The package never extracts or executes artifacts.
