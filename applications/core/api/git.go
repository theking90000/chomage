package coreapi

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
)

type GitOps struct {
	Repository string `yaml:"repository"`
	Branch     string `yaml:"branch"`
}

var repoRE = regexp.MustCompile(`^ssh://git@([a-z0-9][a-z0-9.-]*[a-z0-9])(?::([1-9][0-9]{0,4}))?/([a-zA-Z0-9_][a-zA-Z0-9_.-]*/)*[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

// SSHRepository accepts common Git clone URL spellings. Flux uses a full
// SSH URL. A nonstandard port must be explicit in an ssh:// URL.
func SSHRepository(raw string) (string, error) {
	if strings.HasPrefix(raw, "https://") {
		rest := strings.TrimPrefix(raw, "https://")
		if host, _, _ := strings.Cut(rest, "/"); strings.Contains(host, ":") {
			return "", errors.New("use an explicit SSH URL for a custom port")
		}
		raw = "ssh://git@" + rest
	} else if strings.HasPrefix(raw, "git@") {
		host, repo, ok := strings.Cut(raw, ":")
		if !ok {
			return "", errors.New("expected git@host:path")
		}
		raw = "ssh://" + host + "/" + repo
	}
	m := repoRE.FindStringSubmatch(raw)
	if m == nil || len(raw) > 1024 || strings.Contains(raw, "..") || strings.Contains(m[1], ".-") || strings.Contains(m[1], "-.") {
		return "", errors.New("expected an SSH repository URL without credentials or URL options")
	}
	if m[2] != "" {
		if _, e := strconv.ParseUint(m[2], 10, 16); e != nil {
			return "", errors.New("invalid Git SSH port")
		}
	}
	return raw, nil
}

func (g GitOps) SingleBranch() bool { return g.Branch == "main" }
func (g GitOps) Host() string {
	m := repoRE.FindStringSubmatch(g.Repository)
	if m == nil {
		return ""
	}
	if m[2] != "" && m[2] != "22" {
		return "[" + m[1] + "]:" + m[2]
	}
	return m[1]
}

func (g GitOps) validate() error {
	if repo, err := SSHRepository(g.Repository); err != nil || repo != g.Repository {
		return errors.New("gitops.repository must be a canonical SSH URL for git with an explicit repository path")
	}
	if !g.SingleBranch() {
		return errors.New("the instance must use main")
	}
	return nil
}
