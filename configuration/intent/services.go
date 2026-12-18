package intent

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

type GitOps struct {
	Repository        string `yaml:"repository"`
	Branch            string `yaml:"branch"`
	SyncNamespace     string `yaml:"syncNamespace"`
	WorkloadNamespace string `yaml:"workloadNamespace"`
}
type Service struct {
	Kind    string `yaml:"kind"`
	Machine string `yaml:"machine"`
	Message string `yaml:"message,omitempty"`
	Image   string `yaml:"image,omitempty"`
}

var repoRE = regexp.MustCompile(`^ssh://git@([a-z0-9][a-z0-9.-]*[a-z0-9])/([A-Za-z0-9_-]+/)+[A-Za-z0-9_.-]+\.git$`)
var branchRE = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9/_-]{0,80}$`)
var imageRE = regexp.MustCompile(`^[a-z0-9][-a-z0-9.]*[a-z0-9](:[1-9][0-9]{0,4})?(/[a-z0-9][a-z0-9._-]*)+@sha256:[a-f0-9]{64}$`)

// SingleBranch keeps the reviewed source and derived application tree on main.
// Other branch names identify older, separate generated trees.
func (g GitOps) SingleBranch() bool { return g.Branch == "main" }
func (g GitOps) Host() string {
	host, _, _ := strings.Cut(strings.TrimPrefix(g.Repository, "ssh://git@"), "/")
	return host
}

func (g GitOps) validate() error {
	if !repoRE.MatchString(g.Repository) || strings.Contains(g.Repository, "..") {
		return errors.New("gitops.repository must be an SSH URL for git with an explicit repository path ending in .git")
	}
	if !branchRE.MatchString(g.Branch) || strings.Contains(g.Branch, "//") || strings.HasSuffix(g.Branch, "/") || g.Branch == "master" || g.Branch == "HEAD" {
		return errors.New("gitops.branch must be main or a valid dedicated delivery branch")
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

func (c Config) ServiceNames() []string { return slices.Sorted(maps.Keys(c.Services)) }
func (c Config) validateServices() error {
	if c.GitOps == nil {
		if c.Services != nil || len(c.RetireServices) > 0 {
			return errors.New("services require gitops settings")
		}
		return nil
	}
	if err := c.GitOps.validate(); err != nil {
		return err
	}
	if c.Services == nil {
		return errors.New("explicit services mapping required when GitOps is enabled")
	}
	for _, name := range c.ServiceNames() {
		s := c.Services[name]
		if !Name(name) || len(name) > 48 || name == "kustomization" || strings.HasPrefix(name, "chomage-") {
			return errors.New("invalid or reserved service name")
		}
		m, ok := c.Machines[s.Machine]
		if !ok || m.Hostname == "" {
			return fmt.Errorf("services.%s requires a machine with a verified hostname", name)
		}
		if s.Image != "" && (!imageRE.MatchString(s.Image) || strings.Contains(s.Image, "..")) {
			return fmt.Errorf("services.%s requires an OCI image pinned by digest", name)
		}
		switch s.Kind {
		case "http":
			if strings.TrimSpace(s.Message) == "" || len(s.Message) > 200 || strings.IndexFunc(s.Message, unicode.IsControl) >= 0 {
				return fmt.Errorf("services.%s requires a public single-line message of at most 200 bytes", name)
			}
		default:
			return fmt.Errorf("services.%s has an unsupported kind", name)
		}
	}
	seen := map[string]bool{}
	for _, name := range c.RetireServices {
		_, active := c.Services[name]
		if !Name(name) || active || seen[name] {
			return errors.New("retireServices must name distinct inactive services")
		}
		seen[name] = true
	}
	return nil
}
