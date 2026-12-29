# NetworkMember

A NetworkMember gives one participant its own address and key on a [Network](network.md). Your computer needs a connection of its own to manage a server.

## Example

```yaml
apiVersion: networking.chomage.dev/v1
kind: NetworkMember
metadata:
  name: desk
spec:
  network: home
  address: 10.70.0.1
  key: desk-wireguard
---
apiVersion: networking.chomage.dev/v1
kind: NetworkMember
metadata:
  name: cedar
spec:
  network: home
  address: 10.70.0.2
  key: cedar-wireguard
  endpoint: 192.0.2.10:51820
```

Here `desk` starts the connection to `cedar`. Replace the example endpoint with an address and UDP port that can reach your server.

| Field | What to supply |
| --- | --- |
| `network` | Name of the Network to join. |
| `address` | One usable private address in that network, without a prefix length. |
| `key` | Name of a [Credential](../credentials.chomage.dev/credential.md) containing a WireGuard private key in base64 format. |
| `endpoint` | Optional IPv4 address outside the network followed by a colon and port. |
| `relay` | Set to `true` to forward traffic for two members that both lack endpoints. A relay needs an endpoint. |

## Connections

Each member needs a distinct address and key. Endpoints must also be unique within the network.

```text
Direct connection

desk -----------------> cedar

Connection through a relay

desk ------> pine <------ cedar
```

When two members can only make outgoing connections, they can reach each other through a relay with a reachable endpoint.

[API definition](../../../packages/network/crds/networkmembers.yaml)
