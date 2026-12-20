package profile

import (
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/flux/release"
)

// Seal only this registry login. Never import an entire workstation Docker config.
func (s *Session) AddRegistryCredential(files intent.Files, name string, r intent.Registry, username string, token []byte) error {
	raw, err := release.EncodeLogin(r, username, token)
	if err != nil {
		return err
	}
	defer clear(raw)
	key, err := seal("registry", raw, s.master.Recipient(), s.operator.Recipient())
	if err != nil {
		return err
	}
	return files.PutRegistryCredential(name, r, key)
}

func validLogin(c intent.Config, name string, raw []byte) bool {
	_, token, ok := release.DecodeLogin(c, name, raw)
	clear(token)
	return ok
}

// PullLogin is restricted to the selected Registry in the unlocked checkout.
// The editor can retry discovery before any machine or runtime profile exists.
func (s *Session) PullLogin() (string, []byte, error) {
	if s.desired == nil || s.desired.PullRegistry().Credential == "" {
		return "", nil, errOwner
	}
	name := s.desired.PullRegistry().Credential
	user, token, ok := release.DecodeLogin(*s.desired, name, s.files["registry/"+name])
	if !ok {
		return "", nil, errOwner
	}
	return user, token, nil
}

// RegistryAuth projects only credentials referenced by declared packages.
func (s *Session) RegistryAuth(c intent.Config) (map[string][]byte, error) {
	if !s.matches(c) {
		return nil, errOwner
	}
	auth := map[string][]byte{}
	for _, app := range c.Applications {
		ref := c.Registries[app.Package.Registry].Credential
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
