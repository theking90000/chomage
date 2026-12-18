# Verification record

The original lab used an older instance layout. Historical live observations apply only to that revision. Installation and delivery against a new instance require independent verification.

| Area | Verified | Remaining |
|---|---|---|
| Instance | Strict public resources, reordered and renamed files, nested directories, mixed YAML streams, duplicates and invalid references | Per-package validation beyond the generic application envelope |
| Setup | Initial Git repository and upstream, simulated SSH publication and a fresh clone using only one password | Verify first publication against the operator's chosen host and registered keys |
| Credential recovery | Native Talos secrets and two client profiles, checks of each installation phase after workstation loss, rejected substitutions and expired-client reissue | Prove access against a newly installed platform after losing the original workstation |
| Platform | A previous real installation reported the same healthy Talos, Kubernetes, etcd and Flux observations twice | Fresh installation and the current resource model on real hardware |
| Debian handoff | Downloaded and verified all four pinned boot assets, checked direct SSH using synthetic servers and ran the complete simulated installation with native credential generation | End-to-end boot, independent console pin, disk operation and commissioning |
| Flux | Prior private source, update, drift repair and pruning with an older binding. Current controller safety and native resource translation tested offline | Verify new source filtering, admission, Helm fetch and rollout on a live cluster |
| Dashboard | React, TypeScript, Go, isolated browser and Git tests, local rootless OCI smoke test | Isolated runtime authorization and deployment in the cluster |
| Networking and topology | Offline single-node firewall and multi-node WireGuard rendering, quorum and identity guards | Peer enrollment, network migration, retirement and disaster reconstruction |
| Architectures | Linux amd64 locally and arm64 user-mode emulation for selected components | Native ARM installation and image execution |

## Audit boundaries

The [recovery test](../tests/init_recovery.py) uses a disposable Git remote and an unrelated home directory. The [checkpoint test](../infrastructure/bootstrap/profile/installation_test.go) uses real `talosctl` generation and synthetic addresses. The [installer drill](../infrastructure/bootstrap/installation/run_test.go) checks the sequence of five Git checkpoints and one-time actions across process loss. The [Flux test](../applications/flux/render_test.go) invokes the local Flux renderer. No test in this set sends credentials to a provider, changes a cluster or installs an operating system.

A successful local test cannot certify a remote installation. Establish identity again before using a machine. Treat an interrupted installation as ambiguous until live evidence confirms what happened. See the [architecture](architecture.md), [recovery model](recovery.md) and [coverage matrix](coverage.md).
