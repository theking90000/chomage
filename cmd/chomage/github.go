package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/theking90000/chomage/packages/git/editor"
)

const official = "oci://ghcr.io/theking90000/chomage/charts"

func gh(args ...string) (string, error) {
	return ghInput(nil, args...)
}

func ghInput(input io.Reader, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Stdin = input
	cmd.Env = append(os.Environ(), "GH_HOST=github.com", "GH_PROMPT_DISABLED=1")
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

func (w *wizard) chartVersion(repo editor.ID) string {
	if w.tty == nil {
		return ""
	}
	r, err := w.Get(repo)
	if err != nil || r.Spec()["url"] != official {
		return ""
	}
	return "main"
}

func (w *wizard) githubLogin() string {
	if _, err := exec.LookPath("gh"); err != nil {
		return ""
	}
	login, err := gh("api", "user", "--jq", ".login")
	if err != nil && w.tty != nil && w.yes("GitHub authentication unavailable. Run gh auth login for github.com?", false) {
		cmd := exec.Command("gh", "auth", "login", "--hostname", "github.com")
		cmd.Stdin, cmd.Stdout, cmd.Stderr = w.tty, w.out, w.out
		if cmd.Run() != nil {
			return ""
		}
		login, err = gh("api", "user", "--jq", ".login")
	}
	if err != nil {
		return ""
	}
	return login
}

var repoName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]*/[a-zA-Z0-9_.-]+$`)

func githubRepo(remote string) string {
	const prefix = "ssh://git@github.com/"
	if !strings.HasPrefix(remote, prefix) {
		return ""
	}
	repo := strings.TrimSuffix(strings.TrimPrefix(remote, prefix), ".git")
	if !repoName.MatchString(repo) || strings.HasSuffix(repo, "/.") || strings.HasSuffix(repo, "/..") {
		return ""
	}
	return repo
}

func visibility(repo string) (string, error) {
	return gh("api", "repos/"+repo, "--jq", ".visibility")
}

func (p *syncPlan) access() string {
	if p.writer {
		return "write-enabled"
	}
	return "read-only"
}

func keyStatus(repo string, p *syncPlan) (bool, error) {
	out, err := gh("api", "repos/"+repo+"/keys", "--paginate", "--jq", ".[] | [.key, .read_only] | @tsv")
	if err != nil {
		return false, fmt.Errorf("cannot list deploy keys for %s, check repository administration access", repo)
	}
	for line := range strings.Lines(out) {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			return false, errors.New("invalid GitHub deploy key response")
		}
		if strings.Join(fields[:2], " ") == p.public {
			if p.writer && fields[len(fields)-1] != "false" {
				return false, fmt.Errorf("expected a write-enabled Git Editor key on %s", repo)
			}
			if !p.writer && fields[len(fields)-1] != "true" {
				return false, fmt.Errorf("deploy key on %s has write access, review it in GitHub", repo)
			}
			return true, nil
		}
	}
	return false, nil
}

func (w *wizard) register(repo string, p *syncPlan) error {
	found, err := keyStatus(repo, p)
	if err != nil {
		return err
	}
	if !found {
		if !w.yes("Register the "+p.access()+" deploy key on github.com/"+repo+"?", false) {
			w.manualKey()
			return nil
		}
		// Re-observe after approval, including after an ambiguous API failure.
		found, err = keyStatus(repo, p)
		if err != nil {
			return err
		}
		if !found {
			_, _ = gh("api", "repos/"+repo+"/keys", "-f", "title="+p.title, "-f", "key="+p.public, "-F", fmt.Sprintf("read_only=%t", !p.writer))
			found, err = keyStatus(repo, p)
			if err != nil {
				return err
			}
			if !found {
				return fmt.Errorf("could not register deploy key on %s, check repository policy and permissions", repo)
			}
		}
	}
	fmt.Fprintln(w.out, "✓ "+p.access()+" deploy key verified on", repo)
	return nil
}

func (w *wizard) setupAccess(repo string, p *syncPlan, noRemote bool) error {
	if repo == "" || w.githubLogin() == "" {
		if p.create {
			return errors.New("GitHub authentication lost, rerun chomage git sync")
		}
		w.manualKey()
		return nil
	}
	if p.create && !noRemote {
		return errors.New("remote changed during setup, rerun chomage git sync")
	}
	access, err := visibility(repo)
	if err == nil && p.create {
		return fmt.Errorf("github.com/%s already exists, review it before rerunning chomage git sync", repo)
	}
	if err != nil && !p.writer && noRemote && (p.create || w.yes("Cannot verify "+repo+". Try creating it as a private GitHub repository?", false)) {
		if _, err := gh("repo", "create", repo, "--private"); err != nil {
			return fmt.Errorf("creation of %s unconfirmed, check GitHub and rerun chomage git sync", repo)
		}
		access, err = visibility(repo)
		if err != nil || access != "private" {
			return errors.New("private GitHub repository could not be verified")
		}
	}
	if err != nil {
		w.manualKey()
		return fmt.Errorf("cannot verify github.com/%s, check access and rerun chomage git sync", repo)
	}
	fmt.Fprintf(w.out, "GitHub %s (%s)\n", repo, access)
	if err := w.register(repo, p); err != nil {
		w.manualKey()
		return err
	}
	return nil
}
