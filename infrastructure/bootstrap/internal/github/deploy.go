package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type deployKey struct {
	Key      string `json:"key"`
	ReadOnly *bool  `json:"read_only"`
}

func (k deployKey) matches(key string, readOnly bool) bool {
	return k.Key == key && k.ReadOnly != nil && *k.ReadOnly == readOnly
}

// Register adds missing repository deploy keys. A retry never changes existing grants.
func Register(ctx context.Context, repo string, keys map[string]string) error {
	data, err := run(ctx, nil, "repo", "view", "https://github.com/"+repo, "--json", "nameWithOwner,isEmpty,isPrivate")
	if err != nil {
		return err
	}
	var info struct {
		NameWithOwner      string
		IsEmpty, IsPrivate bool
	}
	if json.Unmarshal(data, &info) != nil || !strings.EqualFold(info.NameWithOwner, repo) || !info.IsEmpty || !info.IsPrivate {
		return errors.New("gh could not confirm the exact empty private GitHub repository")
	}
	endpoint := "repos/" + repo + "/keys"
	data, err = run(ctx, nil, "api", "--hostname", "github.com", endpoint, "--paginate", "--slurp")
	if err != nil {
		return err
	}
	var pages [][]deployKey
	if json.Unmarshal(data, &pages) != nil || len(pages) == 0 {
		return errors.New("cannot verify GitHub deploy keys")
	}
	existing := map[string]deployKey{}
	for _, page := range pages {
		for _, k := range page {
			existing[k.Key] = k
		}
	}
	roles := []string{"git-reader", "git-bootstrap"}
	if _, ok := keys["git-writer"]; ok {
		roles = append(roles, "git-writer")
	}
	for _, role := range roles {
		key := keys[role]
		if !strings.HasPrefix(key, "ssh-ed25519 ") {
			return fmt.Errorf("missing public key for %s", role)
		}
		if k, ok := existing[key]; ok && !k.matches(key, role == "git-reader") {
			return fmt.Errorf("existing %s deploy key has different permissions", role)
		}
	}
	for _, role := range roles {
		key := keys[role]
		if _, ok := existing[key]; ok {
			continue
		}
		readOnly := role == "git-reader"
		data, err = run(ctx, nil, "api", "--hostname", "github.com", endpoint, "--method", "POST", "-f", "title=Chomage "+role, "-f", "key="+key, "-F", fmt.Sprintf("read_only=%t", readOnly))
		if err != nil {
			return fmt.Errorf("registering %s, %w", role, err)
		}
		var added deployKey
		if json.Unmarshal(data, &added) != nil || !added.matches(key, readOnly) {
			return fmt.Errorf("cannot verify %s deploy key permissions", role)
		}
	}
	return nil
}
