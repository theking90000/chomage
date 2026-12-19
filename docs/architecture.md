# Architecture and ownership

An instance is a set of versioned resources. File organization is an operator choice. The same kind and name always identify the same object. The [loader](../configuration/intent/) rejects duplicate identities, invalid references, unknown fields and ambiguous YAML before any action. Source locations are tracked independently so updates can preserve adjacent documents.

## One authority per operation

| Owner | Scope |
|---|---|
| Instance repository | Desired state, public identity pins and encrypted recovery material |
| Operator | Master password, initial Git and provider access, decisions that authorize destructive actions |
| Bootstrap | Host discovery, pre-cluster networking, OS installation, platform identity, control plane bring-up, Flux installation and binding |
| Flux | Continuous source synchronization and application of the product's generic translation |
| Helm and other controllers | Chart rendering and reconciliation of the child objects they own |
| Dashboard | Optional view of Git and live evidence, with reviewed commits to the same branch |

No application list is compiled into bootstrap. An application is a package, a pinned version and chart-specific values. The [translation](gitops.md) runs inside standard Flux. The product owns Helm charts, images, RBAC and mapping rules. This design keeps the public resource contract independent of deployment mechanics.

## Management and cluster networking

[Machine](resources/machine.md) has one address for Debian SSH. [NetworkMember](resources/network.md) attaches a machine or external peer to a Network. ClusterMember assigns Kubernetes roles separately. The current native installer supports one reachable control plane and outbound workers. It reserves the last usable address for the recovery peer.

The [operator transport](../infrastructure/networking/operator/) uses an in-process network stack. A temporary loopback proxy passes native TLS streams to exactly the enrolled hub on TCP 50000 or 6443. The native clients still verify the certificates. Only those clients receive the proxy settings. No host routing changes, Git credentials in the proxy, DNS resolution or persistent tunnel device are needed.

## Identity and interruption

At init each long-lived platform identity gets a [Key resource](resources/key.md). The first Debian SSH exchange presents the server key before authentication. An independent pin mitigates interception on first use. A second signed exchange must match the accepted key. Bootstrap discovers hardware in memory. It verifies the published revision, machine configuration, guest inventory and boot before the approved destructive handoff. Talos receives the configuration through a private [initramfs extension](../infrastructure/machines/debian/README.md).

The CLI derives CA fingerprints from signers and observes the system UID through Kubernetes. It stores no progress in the checkout. Ambiguous observations stop the affected operation. The operator receives only its own age identity through an immutable Kubernetes Secret. The controller itself is deferred.

Recovery starts outside the cluster using the trusted repository and the operator's recovery secret. Only scoped operational identities may be supplied to a workload. See [recovery](recovery.md), [networking](../infrastructure/networking/) and [verification status](progress.md).

## Technical references

The pinned [Talos CLI](https://docs.siderolabs.com/talos/v1.14/reference/cli), [Talos release](https://github.com/siderolabs/talos/releases/tag/v1.14.8), [Flux Git sources](https://v2-10.docs.fluxcd.io/flux/components/source/gitrepositories/), [Kustomization lifecycle](https://v2-10.docs.fluxcd.io/flux/components/kustomize/kustomizations/) and [Kubernetes resource requests](https://kubernetes.io/docs/concepts/resource-management/effective-pod-requests-limits/) define the external interfaces.
