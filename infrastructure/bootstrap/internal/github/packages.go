package github

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
)

const TokenURL = "https://github.com/settings/tokens/new?scopes=read:packages&description=Chomage%20GHCR"

var loginName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9-]{0,38}$")

// Check the actual token's scopes. A typical gh session also grants repository writes.
func packageAccount(ctx context.Context, token []byte) (string, bool, error) {
	data, err := run(ctx, token, "api", "--hostname", "github.com", "--include", "user")
	if err != nil {
		return "", false, err
	}
	resp, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(data)), nil)
	if err != nil {
		return "", false, errors.New("cannot verify GitHub response")
	}
	defer resp.Body.Close()
	var user struct{ Login string }
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&user) != nil || !loginName.MatchString(user.Login) {
		return "", false, errors.New("cannot verify the GitHub account")
	}
	scopes := resp.Header.Values("X-OAuth-Scopes")
	return user.Login, len(scopes) == 1 && scopes[0] == "read:packages", nil
}

// PullAccount returns a token only for a dedicated read-only classic PAT.
// Never request the stored credential of a broader gh session.
func PullAccount(ctx context.Context) (string, []byte, error) {
	user, limited, err := packageAccount(ctx, nil)
	if err != nil || !limited {
		return user, nil, err
	}
	raw, err := run(ctx, nil, "auth", "token", "--hostname", "github.com")
	if err != nil {
		return user, nil, nil
	}
	defer clear(raw)
	token := bytes.TrimSpace(raw)
	if VerifyPullToken(ctx, token) != user {
		return user, nil, nil
	}
	return user, bytes.Clone(token), nil
}

func VerifyPullToken(ctx context.Context, token []byte) string {
	if !bytes.HasPrefix(token, []byte("ghp_")) || bytes.ContainsAny(token, "\r\n\x00") || len(token) > 16384 {
		return ""
	}
	user, limited, err := packageAccount(ctx, token)
	if err != nil || !limited {
		return ""
	}
	return user
}
