package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"unicode/utf8"
)

// Only the GitSync identifies the repository. The local checkout may have
// a different origin, or none at all.
func (w *wizard) webhookRepo(fields spec) string {
	if fields["provider"] != "github" || w.tty == nil {
		return ""
	}
	if _, err := exec.LookPath("gh"); err != nil {
		return ""
	}
	sync, err := w.Get(id("git", "GitSync", fields["gitSync"].(string)))
	if err != nil {
		return ""
	}
	remote, _ := sync.Spec()["url"].(string)
	return githubRepo(remote)
}

func (w *wizard) offerWebhook(name string, fields spec) error {
	ingress := fields["ingress"].(spec)
	path, _ := ingress["path"].(string)
	credential := fields["credentials"].(string)
	url := "GitWatch/" + name + " status.url"
	if path != "" {
		url = "https://" + ingress["domain"].(string) + path
	}
	repo := w.webhookRepo(fields)
	if repo == "" || path == "" || !w.yes(fmt.Sprintf("Register %s for push events on github.com/%s with gh and send the secret from Credential/%s to GitHub?", url, repo, credential), false) {
		fmt.Fprintf(w.out, "When ready, register %s manually for push events with Credential/%s.\n", url, credential)
		if repo != "" && path != "" {
			fmt.Fprintf(w.out, "To retry with gh, rerun chomage add git-watch and select GitWatch/%s.\n", name)
		}
		return w.err
	}
	endpoint := "repos/" + repo + "/hooks"
	exists, err := hookExists(endpoint, url)
	if err != nil {
		return err
	}
	if exists {
		fmt.Fprintf(w.out, "A webhook for %s already exists on %s. Verify its push events and secret in GitHub. Left unchanged.\n", url, repo)
		return nil
	}
	if w.personal == nil {
		if err := w.unlock(); err != nil {
			return err
		}
	}
	secret, err := w.decrypt(credential, w.personal)
	if err != nil {
		return fmt.Errorf("cannot unlock Credential/%s for webhook registration", credential)
	}
	defer clear(secret)
	if !utf8.Valid(secret) || len(bytes.TrimSpace(secret)) == 0 || bytes.ContainsAny(secret, "\r\n") {
		return errors.New("expected a nonempty single-line webhook secret")
	}
	body, err := json.Marshal(spec{"name": "web", "active": true, "events": []string{"push"}, "config": spec{
		"url": url, "content_type": "json", "insecure_ssl": "0", "secret": string(secret),
	}})
	if err != nil {
		return err
	}
	defer clear(body)
	// The request may have succeeded even if the response was lost.
	_, postErr := ghInput(bytes.NewReader(body), "api", endpoint, "--method", "POST", "--input", "-", "--silent")
	found, err := hookExists(endpoint, url)
	if err != nil || !found || postErr != nil {
		return fmt.Errorf("webhook creation unconfirmed on %s. Check GitHub hooks and permissions before retrying chomage add git-watch", repo)
	}
	fmt.Fprintf(w.out, "✓ Registered %s on github.com/%s. Verify delivery once GitWatch is ready.\n", url, repo)
	return nil
}

func hookExists(endpoint, url string) (bool, error) {
	out, err := gh("api", endpoint, "--paginate", "--jq", ".[].config.url")
	if err != nil {
		return false, fmt.Errorf("cannot list %s with gh. Check authentication and webhook permissions", endpoint)
	}
	for line := range strings.Lines(out) {
		if strings.TrimSpace(line) == url {
			return true, nil
		}
	}
	return false, nil
}
