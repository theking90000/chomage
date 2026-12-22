package profile

import (
	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

// Seal only this registry login. Never import an entire workstation Docker config.
func (s *Session) AddRegistryCredential(files resources.Files, name string, r coreapi.Registry, username string, token []byte) error {
	raw, err := coreapi.EncodeRegistryLogin(r, username, token)
	if err != nil {
		return err
	}
	defer clear(raw)
	key, err := seal("registry", raw, s.master.Recipient(), s.operator.Recipient())
	if err != nil {
		return err
	}
	return instance.PutRegistryCredential(files, name, r, key)
}

func validLogin(c instance.Config, name string, raw []byte) bool {
	_, token, ok := decodeLogin(c, name, raw)
	clear(token)
	return ok
}

// PullLogin is restricted to the selected Registry in the unlocked checkout.
// The editor can retry discovery before any machine or runtime profile exists.
func (s *Session) PullLogin(registry string) (string, []byte, error) {
	if s.desired == nil || s.desired.Registries[registry].Credential == "" {
		return "", nil, errOwner
	}
	name := s.desired.Registries[registry].Credential
	user, token, ok := decodeLogin(*s.desired, name, s.files["registry/"+name])
	if !ok {
		return "", nil, errOwner
	}
	return user, token, nil
}

func decodeLogin(c instance.Config, name string, raw []byte) (string, []byte, bool) {
	var host string
	for _, r := range c.Registries {
		if r.Credential == name {
			if host != "" && host != r.Host() {
				return "", nil, false
			}
			host = r.Host()
		}
	}
	return coreapi.DecodeRegistryLogin(raw, host)
}

// RegistryAuth projects the credentials of the declared registries.
func (s *Session) RegistryAuth(c instance.Config) (map[string][]byte, error) {
	if !s.matches(c) {
		return nil, errOwner
	}
	auth := map[string][]byte{}
	for _, registry := range c.Registries {
		ref := registry.Credential
		if ref == "" || auth[ref] != nil {
			continue
		}
		raw := s.files["registry/"+ref]
		if !validLogin(c, ref, raw) {
			return nil, errOwner
		}
		auth[ref] = raw
	}
	return auth, nil
}
