# Private networking

Imagine your laptop is on café Wi-Fi and your server is at home. Chomage needs a way to manage the server without opening its administration tools to the whole internet.

WireGuard gives the two machines an encrypted connection. Each end has a private address and its own key.

## Two addresses for one server

| Address | What it is for |
| --- | --- |
| `192.0.2.10:51820` | An example **endpoint**. The address and port other members use to start a WireGuard connection. |
| `10.70.0.2` | An example **private address**. Chomage uses it to reach the server through that connection. |

Choose a private address range that stays separate from your home network, the server's existing network and the addresses used by Kubernetes. If the server sits behind a router, the router may need to forward the WireGuard UDP port to it.

## Who needs an address?

Give the server and your management connection separate places on the network. For example, `desk` at `10.70.0.1` can manage `cedar` at `10.70.0.2`. Keep `desk` free for management even if you add more servers.

Two members can connect directly when at least one has a reachable endpoint. If neither can receive an incoming connection, a third member with an endpoint can act as a **relay** and forward their traffic.

## What does this give me?

Chomage uses this network to manage your servers. The distribution on your computer opens its connection when needed. It does not set up a permanent VPN for your browser or publish your services. Decide separately how people should reach [your services](cluster.md).

See [Network](../resources/networking.chomage.dev/network.md) for the address range and [NetworkMember](../resources/networking.chomage.dev/network-member.md) for each participant.
