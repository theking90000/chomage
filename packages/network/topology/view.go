// Package topology defines the public NetworkMember data shared by the
// reconciler and the userspace WireGuard client.
package topology

import "net/netip"

// View combines a member's declaration and verified topology. Compare
// Revision when using multiple views of a network in the same decision.
type View struct {
	Subnet   netip.Prefix
	Revision string
	Member
	Status
}

// Member is the public identity declared in NetworkMember.spec.
type Member struct {
	Network   string `json:"network"`
	Address   string `json:"address"`
	PublicKey string `json:"publicKey"`
	Endpoint  string `json:"endpoint,omitempty"`
	Relay     bool   `json:"relay,omitempty"`
}

type Status struct {
	Topology Topology `json:"topology"`
}

// Topology describes the desired WireGuard configuration from one member's perspective.
type Topology struct {
	Address string `json:"address"`
	Peers   []Peer `json:"peers"`
}

type Peer struct {
	PublicKey  string   `json:"publicKey"`
	Endpoint   string   `json:"endpoint,omitempty"`
	AllowedIPs []string `json:"allowedIPs"`
}
