// Package github provides opt-in setup helpers. Reconciliation never calls gh.
package github

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"

	"github.com/theking90000/chomage/integrations/gitaccess"
)

func Available() bool {
	_, err := exec.LookPath("gh")
	return err == nil
}

// Never forward the instance passphrase or display raw gh diagnostics.
func run(ctx context.Context, token []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Dir = "/"
	cmd.Env = append(gitaccess.Environment(cmd.Environ()), "GH_HOST=github.com", "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "GH_DEBUG=", "NO_COLOR=1")
	if len(token) > 0 {
		cmd.Env = append(cmd.Env, "GH_TOKEN="+string(token), "GITHUB_TOKEN=")
	}
	data, err := cmd.Output()
	if err != nil {
		clear(data)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("gh failed, check gh auth status --hostname github.com and the account permissions")
	}
	return data, nil
}

// Repository accepts only canonical github.com SSH URLs, after SSHRepository validation.
func Repository(url string) string {
	path, ok := strings.CutPrefix(url, "ssh://git@github.com/")
	if !ok {
		path, ok = strings.CutPrefix(url, "ssh://git@github.com:22/")
	}
	path = strings.TrimSuffix(path, ".git")
	if !ok || strings.Count(path, "/") != 1 || strings.HasSuffix(path, "/") {
		return ""
	}
	return path
}
