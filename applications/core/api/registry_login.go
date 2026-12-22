package coreapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
)

// A registry Key is always a canonical Docker configuration for one host.
type login struct {
	Auth string `json:"auth"`
}
type dockerConfig struct {
	Auths map[string]login `json:"auths"`
}

func EncodeRegistryLogin(r Registry, username string, token []byte) ([]byte, error) {
	if !r.Valid() || r.Credential == "" || username == "" || strings.ContainsAny(username, ":\r\n\x00") || len(token) == 0 || len(token) > 16384 || bytes.ContainsAny(token, "\r\n\x00") {
		return nil, errors.New("invalid registry login")
	}
	pair := append([]byte(username+":"), token...)
	defer clear(pair)
	return json.Marshal(dockerConfig{map[string]login{r.Host(): {base64.StdEncoding.EncodeToString(pair)}}})
}

// DecodeRegistryLogin checks the host before exposing a token. Only offline
// recovery of an unreferenced Key has no registry host to check.
func DecodeRegistryLogin(raw []byte, host string) (string, []byte, bool) {
	var config dockerConfig
	if json.Unmarshal(raw, &config) != nil || len(config.Auths) != 1 {
		return "", nil, false
	}
	canonical, err := json.Marshal(config)
	defer clear(canonical)
	if err != nil || !bytes.Equal(raw, canonical) {
		return "", nil, false
	}
	for key, login := range config.Auths {
		if host != "" && key != host {
			return "", nil, false
		}
		b, err := base64.StdEncoding.Strict().DecodeString(login.Auth)
		defer clear(b)
		user, token, ok := bytes.Cut(b, []byte(":"))
		if err != nil || !ok || len(user) == 0 || len(token) == 0 || bytes.ContainsAny(b, "\r\n\x00") {
			return "", nil, false
		}
		return string(user), bytes.Clone(token), true
	}
	return "", nil, false
}
