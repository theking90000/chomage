package profile

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/theking90000/chomage/configuration/intent"
	"go.yaml.in/yaml/v3"
)

var errOwner = errors.New("credentials do not match the declared instance, repository or assigned endpoints")

// An empty instance already owns its signing and Git identities. Client
// issuance also fixes the endpoints and assigned peer identities. Waiting
// declarations can be added without invalidating the existing assignments.
// Hardware, installation progress and live identities never enter this record.
func ownership(c intent.Config, clients bool) []byte {
	type owner struct{ Role, Address string }
	v := struct {
		Name   string
		Remote string
		Owners map[string]owner `json:",omitempty"`
		Tunnel *intent.Tunnel   `json:",omitempty"`
	}{Name: c.Cluster.Name}
	if c.GitOps != nil {
		v.Remote = c.GitOps.Repository
	}
	if clients {
		v.Tunnel = c.Tunnel
		v.Owners = map[string]owner{}
		for name, m := range c.Machines {
			if v.Tunnel == nil || v.Tunnel.Peers[name].PublicKey != "" {
				v.Owners[name] = owner{m.Role, m.Address}
			}
		}
	}
	raw, _ := json.Marshal(v)
	return raw
}

// Existing deployments retain the original exact authority checks until the
// operator reviews a proposal to remove their public trust fields.
func owns(c intent.Config, files map[string][]byte) bool {
	raw := files["authority.json"]
	if c.Cluster.Trust != (intent.Trust{}) {
		return bytes.Equal(raw, authority(c))
	}
	pair := files["talosconfig"] != nil
	if pair != (files["kubeconfig"] != nil) || !pair && files[tunnelFile] != nil {
		return false
	}
	return bytes.Equal(raw, ownership(c, pair)) || !pair && bytes.Equal(raw, authority(c))
}

// Derive fingerprints from the same complete signing pairs used to issue
// the clients. The kube-system UID can only come from live observation.
func signerPins(files map[string][]byte) (intent.Trust, error) {
	var export talosSecrets
	if yaml.Unmarshal(files["talos-secrets.yaml"], &export) != nil {
		return intent.Trust{}, errOwner
	}
	t := export.Certs.OS.signingPair("")
	k := export.Certs.K8s.signingPair("")
	if t == nil || k == nil || bytes.Equal(t.Leaf.RawSubjectPublicKeyInfo, k.Leaf.RawSubjectPublicKeyInfo) {
		return intent.Trust{}, errOwner
	}
	return intent.Trust{
		TalosCA:      fmt.Sprintf("sha256:%x", sha256.Sum256(t.Leaf.Raw)),
		KubernetesCA: fmt.Sprintf("sha256:%x", sha256.Sum256(k.Leaf.Raw)),
	}, nil
}

// Public desired configuration has no trust fields. Only local credential
// checks and live access receive a copy with the two signer fingerprints.
func accessConfig(c intent.Config, files map[string][]byte) (intent.Config, error) {
	if c.Cluster.Trust == (intent.Trust{}) {
		pins, err := signerPins(files)
		if err != nil {
			return intent.Config{}, err
		}
		c.Cluster.Trust = pins
	}
	return c, c.ValidateAccess()
}
