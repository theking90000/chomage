// Package topology defines the member views used by the WireGuard client.
package topology

import (
	"bytes"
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

// ParsePrivateKey accepts wg genkey output. Clear the returned private bytes after use.
func ParsePrivateKey(text []byte) ([]byte, string, error) {
	text = bytes.TrimSpace(text)
	raw := make([]byte, base64.StdEncoding.DecodedLen(len(text)))
	n, err := base64.StdEncoding.Strict().Decode(raw, text)
	if err != nil || n != 32 || subtle.ConstantTimeCompare(raw[:n], make([]byte, 32)) == 1 {
		clear(raw)
		return nil, "", errors.New("expected a base64 WireGuard private key")
	}
	key, err := ecdh.X25519().NewPrivateKey(raw[:n])
	if err != nil {
		clear(raw)
		return nil, "", err
	}
	return raw[:n], base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()), nil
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
