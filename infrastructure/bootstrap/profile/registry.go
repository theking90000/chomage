package profile

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
)

type login struct {
	Auth string `json:"auth"`
}
type dockerConfig struct {
	Auths map[string]login `json:"auths"`
}

// Seal only this registry login. Never import an entire workstation Docker config.
func (s *Session) AddRegistryCredential(files intent.Files, name string, r intent.Registry, username string, token []byte) error {
	if !r.Valid() || r.Credential == "" || username == "" || strings.ContainsAny(username, ":\r\n\x00") || len(token) == 0 || len(token) > 16384 || bytes.ContainsAny(token, "\r\n\x00") {
		return errors.New("invalid registry login")
	}
	pair := append([]byte(username+":"), token...)
	defer clear(pair)
	raw, err := json.Marshal(dockerConfig{map[string]login{r.Host(): {base64.StdEncoding.EncodeToString(pair)}}})
	if err != nil {
		return errOwner
	}
	defer clear(raw)
	key, err := seal("registry", raw, s.master.Recipient(), s.operator.Recipient())
	if err != nil {
		return err
	}
	return files.PutRegistryCredential(name, r, key)
}

func validLogin(c intent.Config, name string, raw []byte) bool {
	_, token, ok := decodeLogin(c, name, raw)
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
	user, token, ok := decodeLogin(*s.desired, name, s.files["registry/"+name])
	if !ok {
		return "", nil, errOwner
	}
	return user, token, nil
}

func decodeLogin(c intent.Config, name string, raw []byte) (string, []byte, bool) {
	var config dockerConfig
	if json.Unmarshal(raw, &config) != nil || len(config.Auths) != 1 {
		return "", nil, false
	}
	canonical, err := json.Marshal(config)
	defer clear(canonical)
	if err != nil || !bytes.Equal(raw, canonical) {
		return "", nil, false
	}
	for host, login := range config.Auths {
		b, err := base64.StdEncoding.Strict().DecodeString(login.Auth)
		defer clear(b)
		user, token, ok := bytes.Cut(b, []byte(":"))
		if err != nil || !ok || len(user) == 0 || len(token) == 0 || bytes.ContainsAny(b, "\r\n\x00") {
			return "", nil, false
		}
		for _, r := range c.Registries {
			if r.Credential == name && host != r.Host() {
				return "", nil, false
			}
		}
		return string(user), bytes.Clone(token), true
	}
	return "", nil, false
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
