# Verification record

The end goal is to rebuild the platform and recover a working Jellyfin instance from Git and independent recovery material. The private instance tracks its own evidence and permissions.

| Milestone | Status | Evidence or gap |
|---|---|---|
| A. Validation and planning | Verified locally | Parser, credential permissions, observation order, failures, identity preservation, quorum and empty plan |
| A. Interrupted installation | Simulated only | Debian, maintenance, interrupted reads and resumption. No disk effects |
| B. Adoption | Verified on a real machine | Authenticated Talos 1.14.8, Kubernetes 1.37.1, etcd and Flux 2.10.2. Two identical reports with unchanged profiles |
| C. Installation | Unimplemented | The earlier manual experiment does not validate unattended installation |
| D. Private Flux source | Verified on a real machine | Private SSH source, internal HTTP deployment, update, drift repair, explicit pruning and Kustomization timing repair. No controller replacement tested |
| E. Networking and topology | Simulated only | Quorum guards and refusal of implicit retirement. No network changes |
| F. Multiarchitecture | Verified locally and under emulation | Static Linux amd64 and arm64 binaries with verified SHA-256, tests and CLI under arm64 QEMU. Real ARM execution pending |
| G. Services | Unimplemented | See the coverage matrix |
| H. Independent recovery | Unimplemented | Off-site identity backup and clean restoration pending |
| Jellyfin | Unimplemented | Catalog, accounts, playback and functional recovery pending |

## Resuming

Read the current instructions, instance permissions and progress. Compare Git references and working trees, inspect unfinished operations and revalidate identity. Keep both dedicated profiles outside Git. Never repeat a destructive command based on a journal entry alone.

The observer currently expects configured Talos, dedicated profiles and a reachable Kubernetes API. It infers boot mode from sysfs. It does not yet verify all routes, firewall rules, exact image digests or reboot safety. The etcd check uses membership and per-node service health. No membership change is performed.
