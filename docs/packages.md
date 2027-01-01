# How it works

The same configuration can describe a new installation or one that has been running for months. A command such as `chomage machine add` records the machine you want to manage. On each run Chomage checks what the machine still needs.

## A resource describes a desired state

For example, the following declaration assigns a private IPv4 range to the network named `prod-net`.

```yaml
apiVersion: networking.chomage.dev/v1
kind: Network
metadata:
  name: prod-net
spec:
  subnet: 10.68.0.0/24
```

`apiVersion` selects the API, `kind` identifies the resource type and `metadata.name` gives this instance a name. The settings you control go in `spec`. When a resource reports observations, they appear in `status`. Leave status out of Git.

## References connect declarations

This member belongs to `prod-net` because its `network` field matches the name above. Its `key` names an encrypted [Credential](credentials.md).

```yaml
apiVersion: networking.chomage.dev/v1
kind: NetworkMember
metadata:
  name: node01
spec:
  network: prod-net
  address: 10.68.0.2
  key: node01-wireguard
  endpoint: 192.0.2.10:51820
```

These are excerpts. A working configuration also needs the named key and an endpoint reachable from your computer. The [CLI](commands.md) creates related declarations together.

## What changes over time

Adding another member changes the peers that existing machines should accept. Their declarations can stay the same. Chomage derives the connections from the [network](networking.md) and checks the machines against the new configuration.

The same principle applies to [applications](applications/README.md). A DNS record that follows an Edge can change when a server's address changes, even when nobody edits Git.

[Where reconciliation runs](distributions.md) determines which changes need your computer. [Removing a declaration](init-example.md#removal) can have very different effects on a running application and on a physical disk.
