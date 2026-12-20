package release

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

// EncodeLogin serializes just one pull credential for the declared host.
func EncodeLogin(r intent.Registry, username string, token []byte) ([]byte, error) {
	if !r.Valid() || r.Credential == "" || username == "" || strings.ContainsAny(username, ":\r\n\x00") || len(token) == 0 || len(token) > 16384 || bytes.ContainsAny(token, "\r\n\x00") {
		return nil, errors.New("invalid registry login")
	}
	pair := append([]byte(username+":"), token...)
	defer clear(pair)
	return json.Marshal(dockerConfig{map[string]login{r.Host(): {base64.StdEncoding.EncodeToString(pair)}}})
}

// DecodeLogin accepts only the canonical single-host Docker config and
// verifies every registry using this credential references the same host.
func DecodeLogin(c intent.Config, name string, raw []byte) (string, []byte, bool) {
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
