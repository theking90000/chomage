// Package topology defines the member views used by the WireGuard client.
package topology

import "net/netip"

// View combines a member's declaration and derived topology. Compare
// Revision when using multiple views of a network in the same decision.
type View struct {
	Subnet   netip.Prefix
	Revision string
	Member
	Topology Topology `json:"topology"`
}

// Member is the public identity declared in NetworkMember.spec.
type Member struct {
	Network   string `json:"network"`
	Address   string `json:"address"`
	PublicKey string `json:"publicKey"`
	Endpoint  string `json:"endpoint,omitempty"`
	Relay     bool   `json:"relay,omitempty"`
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
