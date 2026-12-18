# Verification record

The original lab used an older instance layout. Historical live observations apply only to that revision. The current direct SSH installation and portable operator have no end-to-end VPS validation. No VM, disk or Git history should be erased solely to run these checks.

| Area | Verified | Remaining |
|---|---|---|
| Instance | Strict public resources, reordered and renamed files, nested directories, mixed YAML streams, duplicates and invalid references | Per-package validation beyond the generic application envelope |
| Setup | Initial Git repository and upstream, simulated SSH publication, fresh clone with one password, first-machine declaration in a mixed file | Verify first publication against the operator's chosen host and registered keys |
| Credential recovery | One encrypted Key per identity, independent wrapping keys, substitution checks, stable unchanged ciphertext and a clean clone with one password | Verify live access on a fresh machine after loss of the original workstation |
| Platform | A previous real installation reported the same healthy Talos, Kubernetes, etcd and Flux observations twice | Fresh installation and the current resource model on real hardware |
| Debian handoff | Verified stock boot assets, checked root-only SquashFS contents and label, reviewed one-shot SSH transfer with independent digests and simulated the approval path | Actual embedded boot, disk installation and commissioning |
| Flux | Prior private source, update, drift repair and pruning with an older binding. Current translation tested with the Flux CLI. Controller binding, admission and the Helm permission upgrade tested with a disposable Kubernetes v1.37.1 API | Verify source filtering, Helm fetch and rollout on a live cluster |
| Dashboard | React, TypeScript, Go, Chromium and Git edits. Digest checks for both image architectures, local API consent, authorization and dry runs | Publication, real controller reconciliation and pod startup in the cluster |
| Networking and topology | In-process WireGuard transport with synthetic TLS endpoints, restricted CONNECT destinations, generated hub and worker settings, simulated worker join | Verify provider routing, post-install firewall, changing NAT and real private API access |
| Architectures | Native amd64 builds. Earlier revisions also exercised arm64 binaries in user-mode emulation | Native ARM installation and image execution |

## Audit boundaries

The [recovery test](../tests/init_recovery.py) uses a disposable Git remote and an unrelated home directory. The [checkpoint test](../infrastructure/bootstrap/profile/installation_test.go) uses real `talosctl` generation and synthetic addresses. The [installer drill](../infrastructure/bootstrap/installation/run_test.go) checks the sequence of four Git checkpoints and one-time actions across process loss. The [Flux test](../applications/flux/render_test.go) invokes the local Flux renderer. The [local API test](../tests/local_api.sh) runs an isolated API server and etcd, with 91 authorization reviews and four server-side dry runs of a Deployment that references the writer Secret. Only the dedicated installer was allowed. It provides synthetic Git revisions and controller status. No test sends credentials to a provider, changes the live cluster or installs an operating system.

The [worker drill](../infrastructure/bootstrap/installation/worker_test.go) starts with the documented hub, Tunnel and LAN worker, then checks the three additional worker checkpoints. A separate local protocol check used the real `talosctl` v1.14.8 against a synthetic Talos gRPC and COSI server in an isolated loopback namespace. It checked the readback format and dry-run, trial and persistence requests. A second check covered the version and boot identity, installer status, etcd listeners and membership, and a hub with zero or one WireGuard peer. The CLI can omit the optional `local` field from address status. Commissioning and observation now test that format. The server simulated the acknowledgments. These checks do not establish that a real Talos system can apply the change, roll it back or forward packets.

The [packet test](../tests/wireguard/packets_test.go) runs with `make wireguard-test`. WireGuard encrypts packets over isolated UDP loopback with two workers using different source ports. The test relays worker traffic in memory, checks a changed UDP source port and verifies that the hub rejects a worker using the other worker's private address. This leaves real NAT and kernel forwarding untested.

A successful local test cannot certify a remote installation. Establish identity again before using a machine. Treat an interrupted installation as ambiguous until live evidence confirms what happened. See the [architecture](architecture.md), [recovery model](recovery.md) and [coverage matrix](coverage.md).
