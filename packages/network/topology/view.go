// Package topology defines the member views used by the WireGuard client.
package topology

import (
	"crypto/ecdh"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/netip"
)

// View combines a member's declaration and derived topology. Compare
// Revision when using multiple views of a network in the same decision.
type View struct {
	Subnet   netip.Prefix
	Revision string
	Member
	Topology Topology `json:"topology"`
}

// Member combines NetworkMember.spec with the public key derived from Key.
type Member struct {
	Network   string `json:"network"`
	Address   string `json:"address"`
	Key       string `json:"key"`
	PublicKey string `json:"-"`
	Endpoint  string `json:"endpoint,omitempty"`
	Relay     bool   `json:"relay,omitempty"`
}

// PublicKey derives the WireGuard public key from a raw private key.
func PublicKey(raw []byte) (string, error) {
	key, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil || subtle.ConstantTimeCompare(raw, make([]byte, 32)) == 1 {
		return "", errors.New("invalid WireGuard private key")
	}
	return base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()), nil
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
