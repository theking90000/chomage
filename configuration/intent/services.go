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

const (
	OperatorName    = "chomage-operator"
	OperatorPackage = "operator"
)

// The bootstrap CLI owns the platform release, including its initial installation.
func BootstrapApplication(name, pkg string) bool {
	return name == OperatorName || pkg == OperatorPackage
}

// Application selects one packaged chart. Chart-specific values belong to the
// chart schema, never to the platform binary.
type Application struct {
	Package string         `yaml:"package"`
	Version string         `yaml:"version"`
	Values  map[string]any `yaml:"values,omitempty"`
	// Only a separate, explicitly typed resource can request Git access.
	Repository *RepositoryGrant `yaml:"-"`
}

// RepositoryGrant requests a credential boundary around one otherwise
// ordinary application. A request in Git alone never grants access.
type RepositoryGrant struct {
	Access      string `yaml:"access"`
	ChartDigest string `yaml:"chartDigest"`
}

type repositoryApplication struct {
	Application     `yaml:",inline"`
	RepositoryGrant `yaml:",inline"`
}

func (a Application) Kind() string {
	if a.Repository != nil {
		return "RepositoryApplication"
	}
	return "Application"
}

// RepositoryClient is unique in a valid instance. Each protected release
// needs a separate credential trust domain.
func (c Config) RepositoryClient() (string, Application, bool) {
	for name, app := range c.Applications {
		if app.Repository != nil {
			return name, app, true
		}
	}
	return "", Application{}, false
}

var imagePath = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*(:[1-9][0-9]{0,4})?(/[a-z0-9]+([._-]+[a-z0-9]+)*)+$`)

// RepositoryImage returns an immutable, tag-free reference. No service
// account, projected credentials or registry secret can be supplied in Git.
func (a Application) RepositoryImage() (string, bool) {
	image, ok := a.Values["image"].(map[string]any)
	if !ok || len(image) != 2 {
		return "", false
	}
	repo, _ := image["repository"].(string)
	digest, _ := image["digest"].(string)
	return pinnedImage(repo, digest)
}

func pinnedImage(repo, digest string) (string, bool) {
	if !Digest(digest) || !validImagePath(repo) {
		return "", false
	}
	return repo + "@" + digest, true
}

func validImagePath(repo string) bool {
	if len(repo) > 255 || strings.Contains(repo, "..") || !imagePath.MatchString(repo) {
		return false
	}
	host, _, _ := strings.Cut(repo, "/")
	if _, p, ok := strings.Cut(host, ":"); ok {
		if _, e := strconv.ParseUint(p, 10, 16); e != nil {
			return false
		}
	} else if !strings.Contains(host, ".") && host != "localhost" {
		return false
	}
	return true
}

func (a Application) checkGrant(charts string) error {
	g := a.Repository
	if g == nil || (g.Access != "read" && g.Access != "write") {
		return errors.New("repository access must be read or write")
	}
	if !strings.HasPrefix(charts, "oci://") || !Digest(g.ChartDigest) {
		return errors.New("repository access requires a pinned chartDigest and an OCI chart source")
	}
	if _, ok := a.RepositoryImage(); !ok {
		return errors.New("repository access requires a registry-qualified image repository and sha256 digest")
	}
	for key := range a.Values {
		switch key {
		case "image", "resources", "scratchSize", "tolerateControlPlane":
		default:
			return errors.New("unsupported repository application value, Git credentials and binding are supplied by the platform")
		}
	}
	return nil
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
	if g.SyncNamespace == OperatorNamespace || g.WorkloadNamespace == OperatorNamespace {
		return errors.New("chomage-system is reserved for bootstrap")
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

// ValidApplication is shared by the Git reader and the in-cluster controller.
func ValidApplication(name, pkg, version string) bool {
	return Name(name) && len(name) <= 48 && Name(pkg) && len(version) <= 128 && chartVersion.MatchString(version)
}

// DeliveryPrerequisites runs before machine installation or changes to Flux.
func (c Config) DeliveryPrerequisites() error {
	image := c.OperatorImageRef()
	if c.Charts == "" || image == "" {
		return errors.New("bootstrap requires a Registry and Application chomage-operator")
	}
	digest := c.Applications[OperatorName].OperatorDigest()
	if c.Cluster.Operator.SelfUpdate {
		if digest == PreviousOperatorDigest {
			return errors.New("the previous operator cannot self-update, set its Application image digest to " + operatorImageDigest)
		}
	} else if digest != operatorImageDigest && digest != PreviousOperatorDigest {
		return errors.New("operator image is not trusted by this bootstrap binary, restore " + operatorImageDigest + " or enable Cluster.spec.operator.selfUpdate")
	}
	return nil
}

// Bootstrap trusts this release pair independently of the Git writer.
// A Registry can mirror the artifacts but cannot substitute executable code.
const (
	OperatorNamespace      = "chomage-system"
	operatorVersion        = "1.0.0"
	OperatorChartDigest    = "sha256:3550c19b785d85726a7bf1af71d05840f6f4ce31127750cd6f3fbe6ea25f34fe"
	operatorImageDigest    = "sha256:c2ce99061b5f02567de6f55f524187201360f04f0b07c8a892f8d922f38feada"
	PreviousOperatorDigest = "sha256:c256733c0ce0d5b6c59ebedac636dbf474b2261beeb8369921e83d5d290eefdc"
)

func DefaultOperator() Application {
	return Application{Package: OperatorPackage, Version: operatorVersion, Values: map[string]any{"image": map[string]any{"digest": operatorImageDigest}}}
}

// OperatorDigest accepts only the reserved Application's image input.
// Bootstrap owns its chart, image repository and all other release values.
func (a Application) OperatorDigest() string {
	image, _ := a.Values["image"].(map[string]any)
	digest, _ := image["digest"].(string)
	if a.Repository != nil || a.Package != OperatorPackage || a.Version != operatorVersion ||
		len(a.Values) != 1 || len(image) != 1 || !Digest(digest) {
		return ""
	}
	return digest
}

func (c Config) OperatorImageRef() string {
	digest := c.Applications[OperatorName].OperatorDigest()
	if digest == "" || c.PullRegistry().Repository == "" {
		return ""
	}
	ref, _ := pinnedImage(c.PullRegistry().Repository+"/images/operator", digest)
	return ref
}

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
	hasClient := false
	for _, name := range c.ApplicationNames() {
		a := c.Applications[name]
		if BootstrapApplication(name, a.Package) && (name != OperatorName || c.OperatorImageRef() == "") {
			return errors.New("reserve package operator for Application chomage-operator with a Registry and values.image.digest only")
		}
		if a.Repository != nil {
			if hasClient {
				return errors.New("only one RepositoryApplication can use the dedicated repository identity")
			}
			if err := a.checkGrant(c.Charts); err != nil {
				return fmt.Errorf("application %s, %w", name, err)
			}
			hasClient = true
		}
		if !ValidApplication(name, a.Package, a.Version) {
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
