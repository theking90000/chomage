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
	var config dockerConfig
	if json.Unmarshal(raw, &config) != nil || len(config.Auths) != 1 {
		return false
	}
	canonical, err := json.Marshal(config)
	defer clear(canonical)
	if err != nil || !bytes.Equal(raw, canonical) {
		return false
	}
	for host, login := range config.Auths {
		b, err := base64.StdEncoding.Strict().DecodeString(login.Auth)
		defer clear(b)
		user, token, ok := bytes.Cut(b, []byte(":"))
		if err != nil || !ok || len(user) == 0 || len(token) == 0 || bytes.ContainsAny(b, "\r\n\x00") {
			return false
		}
		for _, r := range c.Registries {
			if r.Credential == name && host != r.Host() {
				return false
			}
		}
	}
	return true
}

func (s *Session) RegistryAuth(c intent.Config) ([]byte, error) {
	ref := c.PullRegistry().Credential
	if ref == "" {
		return nil, nil
	}
	raw := s.files["registry/"+ref]
	if !s.matches(c) || !validLogin(c, ref, raw) {
		return nil, errOwner
	}
	return bytes.Clone(raw), nil
}
