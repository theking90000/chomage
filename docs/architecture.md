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

[Machine](resources/machine.md) has one address for Debian SSH. [Tunnel](resources/tunnel.md) specifies a stable hub endpoint and the private subnet. The hub accepts WireGuard UDP, authenticates the peer and routes only its assigned addresses. Its operator peer can use the private APIs from a new public IP. A LAN worker can connect outward through NAT. The workstation leaves the data path when bootstrap exits. Without a Tunnel, a standalone host restricts administration to the observed IPv4 source.

The [operator transport](../infrastructure/networking/operator/) uses an in-process network stack. A temporary loopback proxy passes native TLS streams to exactly the enrolled hub on TCP 50000 or 6443. The native clients still verify the certificates. Only those clients receive the proxy settings. No host routing changes, Git credentials in the proxy, DNS resolution or persistent tunnel device are needed.

## Identity and interruption

At init each long-lived platform identity gets a [Key resource](resources/key.md). The first Debian SSH exchange presents the server key before authentication. An independent pin mitigates interception on first use. A second signed exchange must match the accepted key. Bootstrap records the hardware UUID, MAC, firmware, disk and exact capacity after approval. Before a single destructive handoff it verifies the published reservation, machine configuration, guest inventory and boot again. The native Talos configuration travels over that SSH connection in a private [initramfs extension](../infrastructure/machines/debian/README.md). The installed platform authenticates through the preexisting signers.

The platform's public CA pins precede its Kubernetes identity. A pending installation is ineligible for ordinary reconciliation. The encrypted recovery Key binds the stage, machine and platform inputs. A trusted Kubernetes API supplies the `kube-system` UID. It stays fixed as workers join. A queued Machine has no credentials, routes or firewall grants. Bootstrap enrolls one at a time, verifies existing peers and confirms the new boot through both Talos and Kubernetes. Ordinary reconciliation resumes once all machines are bound. A timeout is inconclusive. An unknown write result never justifies a repeated disk install or a second etcd bootstrap.

Recovery starts outside the cluster using the trusted repository and the operator's recovery secret. Only scoped operational identities may be supplied to a workload. See [recovery](recovery.md), [networking](../infrastructure/networking/) and [verification status](progress.md).

## Technical references

The pinned [Talos CLI](https://docs.siderolabs.com/talos/v1.14/reference/cli), [Talos release](https://github.com/siderolabs/talos/releases/tag/v1.14.8), [Flux Git sources](https://v2-10.docs.fluxcd.io/flux/components/source/gitrepositories/), [Kustomization lifecycle](https://v2-10.docs.fluxcd.io/flux/components/kustomize/kustomizations/) and [Kubernetes resource requests](https://kubernetes.io/docs/concepts/resource-management/effective-pod-requests-limits/) define the external interfaces.
