package intent

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type GitOps struct {
	Repository        string `yaml:"repository"`
	Branch            string `yaml:"branch"`
	SyncNamespace     string `yaml:"syncNamespace"`
	WorkloadNamespace string `yaml:"workloadNamespace"`
}

// Application selects one packaged chart. Chart-specific values belong to the
// chart schema, never to the platform binary.
type Application struct {
	Package string         `yaml:"package"`
	Version string         `yaml:"version"`
	Values  map[string]any `yaml:"values,omitempty"`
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
	if g.SyncNamespace == g.WorkloadNamespace {
		return errors.New("isolate sync credentials from the workload namespace")
	}
	for _, ns := range []string{g.SyncNamespace, g.WorkloadNamespace} {
		if !Name(ns) || ns == "default" || ns == "flux-system" || strings.HasPrefix(ns, "kube-") {
			return errors.New("dedicated sync and workload namespaces required")
		}
	}
	return nil
}

func (c Config) ApplicationNames() []string { return slices.Sorted(maps.Keys(c.Applications)) }

var chartVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9a-zA-Z.-]+)?$`)
var chartPath = regexp.MustCompile(`^(/[a-z0-9][a-z0-9_.-]*)*/?$`)

func (c Config) validateApplications() error {
	if c.GitOps == nil {
		if len(c.Applications) != 0 || c.Charts != "" {
			return errors.New("applications require a Git repository")
		}
		return nil
	}
	if err := c.GitOps.validate(); err != nil {
		return err
	}
	if c.Charts != "" {
		u, err := url.Parse(c.Charts)
		if err != nil || (u.Scheme != "oci" && u.Scheme != "https") || u.User != nil || u.Hostname() == "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(c.Charts, "#%") || !chartPath.MatchString(u.Path) || strings.Contains(u.Path, "..") || len(c.Charts) > 512 {
			return errors.New("cluster charts must be an OCI or HTTPS repository without credentials")
		}
	}
	for _, name := range c.ApplicationNames() {
		a := c.Applications[name]
		if !Name(name) || len(name) > 48 || !Name(a.Package) || len(a.Version) > 128 || !chartVersion.MatchString(a.Version) {
			return errors.New("expected a short application name, package and exact chart version")
		}
		if raw, ok := a.Values["machine"]; ok {
			n, ok := raw.(string)
			if _, exists := c.Machines[n]; !ok || !exists {
				return fmt.Errorf("application %s references an unknown machine", name)
			}
		}
	}
	return nil
}
