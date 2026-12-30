package main

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"
)

func gitIdentity() error {
	for _, key := range []string{"GIT_AUTHOR_IDENT", "GIT_COMMITTER_IDENT"} {
		if _, err := git(nil, "var", key); err != nil {
			return errors.New("check Git identity with git config user.name and git config user.email before setup")
		}
	}
	return nil
}

func currentBranch() string {
	branch, _ := git(nil, "symbolic-ref", "--short", "HEAD")
	return branch
}

func validBranch(branch string) bool {
	b, err := git(nil, "check-ref-format", "--branch", branch)
	return err == nil && b == branch
}

func sshURL(raw string) (string, error) {
	invalid := errors.New("expected an SSH or HTTPS repository URL without credentials or URL parameters")
	if strings.IndexFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return "", invalid
	}
	if !strings.Contains(raw, "://") {
		host, path, ok := strings.Cut(raw, ":")
		if !ok || !strings.Contains(host, "@") {
			return "", invalid
		}
		raw = "ssh://" + host + "/" + path
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || len(u.Path) < 2 || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || strings.Contains(raw, "%") {
		return "", invalid
	}
	if _, ok := u.User.Password(); ok {
		return "", invalid
	}
	switch u.Scheme {
	case "https":
		if u.User != nil || u.Port() != "" {
			return "", invalid
		}
		u.Scheme = "ssh"
		u.User = url.User("git")
	case "ssh":
	default:
		return "", invalid
	}
	if strings.EqualFold(u.Host, "github.com") {
		u.Host = "github.com"
		if u.User == nil {
			u.User = url.User("git")
		}
		repo := githubRepo(u.String())
		if repo == "" {
			return "", invalid
		}
		return "ssh://git@github.com/" + repo + ".git", nil
	}
	return u.String(), nil
}

// Prefer the upstream, then origin or the sole configured remote.
func localRemote() (string, string, error) {
	names, err := git(nil, "remote")
	if err != nil || names == "" {
		return "", "", err
	}
	upstream, _ := git(nil, "for-each-ref", "--format=%(upstream:remotename)", "refs/heads/"+currentBranch())
	name := ""
	for _, n := range strings.Split(names, "\n") {
		if n == upstream {
			name = n
			break
		}
		if n == "origin" || n == names {
			name = n
		}
	}
	if name == "" || strings.HasPrefix(name, "-") {
		return "", "", errors.New("ambiguous Git remotes, configure a branch upstream")
	}
	raw, err := git(nil, "remote", "get-url", name)
	if err != nil {
		return "", "", errors.New("cannot read Git remote")
	}
	remote, err := sshURL(raw)
	return name, remote, err
}

func (w *wizard) repository(name string) (string, bool, error) {
	remote, def, err := localRemote()
	if err != nil {
		fmt.Fprintln(w.out, "! Cannot infer repository:", err)
	}
	if err == nil && remote == "" && w.tty != nil {
		if login := w.githubLogin(); login != "" && w.yes("Create a private GitHub repository and add origin as "+login+" after commit?", false) {
			repo := w.ask("GitHub owner/repository", login+"/"+name)
			if !repoName.MatchString(repo) {
				return "", false, errors.New("expected owner/repository")
			}
			target, err := sshURL("ssh://git@github.com/" + repo + ".git")
			return target, true, err
		}
	}
	target, err := sshURL(w.ask("Repository SSH URL", def))
	return target, false, err
}

func (w *wizard) finish(head string) error {
	if w.watchName != "" {
		watch, err := w.Get(id("git", "GitWatch", w.watchName))
		if err != nil {
			return err
		}
		if err := w.offerWebhook(w.watchName, watch.Spec()); err != nil {
			return err
		}
	}
	p := w.syncPlan
	if p != nil && p.writer {
		fmt.Fprintf(w.out, "Git Editor writer for %s · %s\n", p.url, p.branch)
		if w.tty == nil {
			w.manualKey()
		}
	} else if p != nil {
		fmt.Fprintf(w.out, "GitSync %s · %s (apply the operator and GitSync declarations for first use)\n", p.url, p.branch)
	}
	if w.tty == nil {
		return nil
	}
	if now, err := cleanHead(); err != nil || now != head {
		return errors.New("checkout changed, review before publishing")
	}
	name, remote, err := localRemote()
	if p != nil {
		repo := githubRepo(p.url)
		if err := w.setupAccess(repo, p, err == nil && name == ""); err != nil {
			return err
		}
		if err == nil && name == "" && (p.create || w.yes("Add origin for "+p.url+"?", false)) {
			target := p.url
			if repo != "" {
				if protocol, _ := gh("config", "get", "git_protocol", "--host", "github.com"); protocol == "https" {
					target = "https://github.com/" + repo + ".git"
				}
			}
			if _, e := git(nil, "remote", "add", "origin", target); e != nil {
				return errors.New("could not add origin, review git remote")
			}
			name, remote, err = localRemote()
		}
	}
	if err != nil {
		fmt.Fprintln(w.out, "! Push manually:", err)
		return nil
	}
	if name == "" {
		fmt.Fprintln(w.out, "Local only. No Git remote configured.")
		return nil
	}
	branch := currentBranch()
	if p != nil && (remote != p.url || branch != p.branch) {
		fmt.Fprintln(w.out, "! Local remote or branch differs from GitSync. Review before pushing manually.")
		return nil
	}
	if !validBranch(branch) {
		return errors.New("check out a local branch before publishing")
	}
	return w.publish(name, remote, branch, head)
}

func (w *wizard) manualKey() {
	fmt.Fprintf(w.out, "Verify or register this %s deploy key manually:\n%s %s\n", w.syncPlan.access(), w.syncPlan.public, w.syncPlan.title)
}

func pushMatches(name, remote string) bool {
	raw, err := git(nil, "remote", "get-url", "--push", "--all", name)
	target, e := sshURL(raw)
	return err == nil && e == nil && target == remote
}

func published(name, branch, head string) (bool, error) {
	out, err := git(nil, "ls-remote", "--heads", name, "refs/heads/"+branch)
	if err != nil {
		return false, errors.New("could not check remote branch, verify Git authentication")
	}
	return strings.HasPrefix(out, head+"\t"), nil
}

func (w *wizard) publish(name, remote, branch, head string) error {
	if !pushMatches(name, remote) {
		return errors.New("push destination differs or is ambiguous, review Git remotes")
	}
	done, err := published(name, branch, head)
	if err != nil {
		return err
	}
	if !done {
		if !w.yes(fmt.Sprintf("Push %s and its history to %s (%s) branch %s?", head[:8], remote, name, branch), false) {
			return nil
		}
		now, e := cleanHead()
		if e != nil || now != head || currentBranch() != branch || !pushMatches(name, remote) {
			return errors.New("push target changed, check Git configuration")
		}
		if _, err = git(nil, "-c", "push.followTags=false", "push", name, head+":refs/heads/"+branch); err != nil {
			return errors.New("push failed, check Git access and branch history before retrying")
		}
		done, err = published(name, branch, head)
		if err != nil || !done {
			return errors.New("push unverified, check the remote branch")
		}
		if upstream, _ := git(nil, "for-each-ref", "--format=%(upstream)", "refs/heads/"+branch); upstream == "" {
			if _, err := git(nil, "branch", "--set-upstream-to="+name+"/"+branch, branch); err != nil {
				fmt.Fprintln(w.out, "! Pushed but could not set branch upstream")
			}
		}
	}
	fmt.Fprintf(w.out, "✓ %s/%s is up to date at %s\n", name, branch, head[:8])
	return nil
}
