# Machine

A `Machine` declares one server in the [instance resource set](README.md). Put the resource in **any tracked `*.yaml` file** in the instance repository, at the root or in an ordinary subdirectory. A file can contain several resources separated by `---`. The identity is `Machine` plus `metadata.name`. Moving the document preserves that identity.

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

With the change committed on `main`, run `bootstrap` from the instance checkout. For a first installation with no declared machines, `bootstrap` can ask for the same information and create the resource. Bootstrap installs one control plane first. A [Tunnel](tunnel.md) lets workers join this hub.

Register the public line from [Key](key.md) `machine`, field `spec.publicKey`, on the Debian account. This is the machine **login** key. The server has its own **host** key. The wizard fetches and displays the server's signed Ed25519 fingerprint before authentication. An independent pin can be a full `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub` line, the `SHA256:…` token or just the digest. A failed check leaves your declaration in place.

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

The name is arbitrary. Bootstrap discovers the architecture. Each guest needs the machine login key and a provider recovery route. Leave identity and peer assignments to bootstrap. The hub comes first, then workers in name order. An interrupted enrollment keeps its target.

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
| `spec.provisioning.user` | Optional SSH account, `debian` with passwordless sudo or `root`. If omitted, bootstrap asks and offers `debian`. |
| `spec.provisioning.port` | Optional numeric SSH port. Defaults to 22. |
| `spec.arch` | Optional hardware constraint. Set `amd64` or `arm64` to require a match. |
| `spec.firmware` | Optional boot constraint. First installation supports amd64 with `bios` and arm64 with `uefi`, subject to [the preflight checks](../../infrastructure/machines/debian/README.md). |

For a nonstandard SSH port or a preselected account, add this block inside `spec`.

```yaml
  provisioning:
    user: root
    port: 2222
```

## Fields bootstrap records

After a verified, read-only inspection, the `enroll` approval records the discovered facts **in the original document**. Neighboring resources keep their paths. Bootstrap updates the Cluster and encrypted Key resources together with the machine and verifies publication. Debian keeps running at this point.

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

`bootstrap --validate` checks the resource set locally. For a new instance, a queued worker or an interrupted installation, `bootstrap --plan` reports the next step offline. The first SSH connection displays the presented Ed25519 fingerprint before authentication. Compare against an independently trusted fingerprint if available. Choosing `y` accepts the risk of first-use trust. Subsequent connections must present the exact same key.

**Stop before `erase` to leave Debian online.** That approval covers the RAM handoff and the disk installation. The separate `initialize` approval creates the first etcd cluster. Changes you approved on existing peers may already be active.

Flux excludes Machine resources from application deployment. Deleting a Machine from Git never authorizes disk erasure or voter removal. See [first installation](../../infrastructure/bootstrap/installation/README.md) for checkpoints and recovery.
