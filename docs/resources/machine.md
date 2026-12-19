# Machine

A `Machine` declares one server in the [instance resource set](README.md). Put the resource in **any `*.yaml` file** in the instance repository, at the root or in an ordinary subdirectory. A file can contain several resources separated by `---`. The identity is `Machine` plus `metadata.name`. Moving the document preserves that identity.

## New machine

Run `chomage create machine` for the interactive version. It records the name, address, role, account and SSH port before contacting the guest. The example below uses only the required fields. For the first server in a fresh instance, replace `192.0.2.10` with the guest's management IPv4 address.

```yaml
apiVersion: chomage.dev/v1
kind: Machine
metadata:
  name: beacon
spec:
  role: controlplane
  address: 192.0.2.10
```

Commit the YAML and push to `main`, then run `chomage` from a clean checkout. It reads Git without making edits. A standalone Machine can use temporary client profiles issued from the signers created at init. For a [Tunnel](tunnel.md), declare it alongside the Machine and run `chomage publish` to review the peers and encrypted keys in one commit.

Register the public line from [Key](key.md) `machine`, field `spec.publicKey`, on the Debian account. This is the machine **login** key. The server has its own **host** key. The disk prompt displays its Ed25519 fingerprint. Verify this against an independently trusted source before accepting first use.

## New worker

In an instance with a [Tunnel](tunnel.md), add another Machine anywhere. You can declare workers alongside the first hub or after it is ready. Here the workstation can reach a guest over its LAN.

```yaml
apiVersion: chomage.dev/v1
kind: Machine
metadata:
  name: arm
spec:
  role: worker
  address: 192.168.10.11
```

The name is arbitrary. Bootstrap discovers the architecture. Each guest needs the machine login key and a provider recovery route. Leave identity and peer assignments to bootstrap. The hub comes first, then workers in name order.

The worker initiates its WireGuard connection to the hub. A LAN address works for the SSH handoff when the workstation can reach it. Review the [peer change and recovery steps](tunnel.md#adding-workers) before approving any interruption.

## Fields you choose

| Field | Meaning |
|---|---|
| `apiVersion` | `chomage.dev/v1` |
| `kind` | `Machine` |
| `metadata.name` | Unique name of 1–63 lowercase letters, digits or hyphens. Begin with a letter and end with a letter or digit. |
| `spec.role` | `controlplane` or `worker`. The first machine must be a `controlplane`. A populated inventory needs a positive odd number of control planes. |
| `spec.address` | Unique management IP reachable from the workstation. Use a LAN address for a reachable local guest or a public address for a VPS. Fresh enrollment uses IPv4, without a port or SSH alias. The [Tunnel](tunnel.md) owns private node addresses and the UDP endpoint. |
| `spec.hostname` | Optional node hostname. Defaults to the resource name during discovery. |
| `spec.provisioning.user` | Optional SSH account, `debian` with passwordless sudo or `root`. Defaults to `debian`. |
| `spec.provisioning.port` | Optional numeric SSH port. Defaults to 22. |
| `spec.arch` | Optional hardware constraint. Set `amd64` or `arm64` to require a match. |
| `spec.firmware` | Optional boot constraint. First installation supports amd64 with `bios` and arm64 with `uefi`, subject to [the preflight checks](../../infrastructure/machines/debian/README.md). |

For a nonstandard SSH port or a preselected account, add this block inside `spec`.

```yaml
  provisioning:
    user: root
    port: 2222
```

## Optional identity constraints

Leave these fields absent for discovery. A normal run keeps observed hardware in memory. Explicit constraints must match the guest.

| Field | Meaning |
|---|---|
| `spec.hostname`, `spec.arch`, `spec.firmware` | Resolved node name and checked platform |
| `spec.identity.uuid` | Unique hardware system UUID in lowercase |
| `spec.identity.mac` | Unique unicast MAC of the management interface |
| `spec.identity.disk` | Whole system disk path, such as `/dev/vda` |
| `spec.identity.bytes` | Exact integer disk capacity in bytes, at least 2 GiB and divisible by 512 |
| `spec.provisioning.hostKey` | Verified Ed25519 host public key without an SSH comment |
| `spec.provisioning.link` | Name of the management interface |
| `spec.provisioning.adminIPv4` | SSH source observed during enrollment as an IPv4 `/32`. On a Tunnel it only binds the Debian handoff. A standalone host also uses it for management access after installation. |

Leave `identity`, `hostKey`, `link` and `adminIPv4` absent for discovery. A fully pre-enrolled first server needs the complete hardware identity, hostname, platform and provisioning details. A partial identity is rejected. A changed identity stops reconciliation. Never remove recorded pins to authorize a replacement.

The [combined example](../../examples/chomage.yaml) describes an already installed machine for offline observation. Its example trust values are synthetic. Keep the Cluster and Key resources from your own instance.

## What the resource authorizes

`chomage --validate` checks the resources locally. `chomage --plan` reports missing declarations or credentials offline and uses live reads when the required credentials exist.

**Decline disk erasure to keep Debian online.** A positive answer covers the RAM handoff and disk installation on the displayed guest. Deleting a Machine from Git never authorizes disk erasure or voter removal. See [first installation](../../infrastructure/bootstrap/installation/README.md).
