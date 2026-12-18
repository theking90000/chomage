// Package delivery publishes a dedicated generated Git tree and reconciles
// the small set of platform objects needed to connect Flux to that tree.
package delivery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/theking90000/chomage/applications"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/gitaccess"
)

const generator = "chomage/gitops/v1"
const kustomization = "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n  - resources.yaml\n"

type manifest struct {
	Schema    string            `json:"schema"`
	Namespace string            `json:"namespace"`
	Services  map[string]string `json:"services"`
	SHA256    string            `json:"sha256"`
}

type repository struct {
	dir, remote, ref string
	readURL, profile string
}
type publication struct {
	previous string
	files    map[string][]byte
	changed  bool
}

var gitOID = regexp.MustCompile(`^([a-f0-9]{40}|[a-f0-9]{64})$`)

func (r repository) git(ctx context.Context, in []byte, args ...string) ([]byte, error) {
	if len(args) == 0 {
		return nil, errors.New("missing git operation")
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-c", "http.followRedirects=false"}, args...)...)
	cmd.Dir = r.dir
	cmd.Env = gitaccess.Environment(os.Environ())
	if (args[0] == "ls-remote" || args[0] == "fetch") && r.readURL != "" {
		env, e := gitaccess.Pinned(r.profile, "flux")
		if e != nil {
			return nil, e
		}
		cmd.Env = env
	}
	cmd.Stdin = bytes.NewReader(in)
	cmd.WaitDelay = time.Second
	b, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s failed, check repository access and branch history", args[0])
	}
	if len(b) > 8<<20 {
		return nil, errors.New("Git response too large")
	}
	return b, nil
}
func (r repository) text(ctx context.Context, args ...string) (string, error) {
	b, err := r.git(ctx, nil, args...)
	return strings.TrimSpace(string(b)), err
}

func openRepository(ctx context.Context, path string, c intent.Config) (repository, error) {
	absolute, err := filepath.Abs(path)
	if err != nil || filepath.Base(absolute) != "chomage.yaml" || c.GitOps == nil {
		return repository{}, errors.New("delivery requires a tracked chomage.yaml at the instance root")
	}
	r := repository{dir: filepath.Dir(absolute), remote: "origin", ref: "refs/heads/" + c.GitOps.Branch}
	root, err := r.text(ctx, "rev-parse", "--show-toplevel")
	if err != nil || root != r.dir {
		return repository{}, errors.New("use the instance repository root")
	}
	for _, args := range [][]string{{"remote", "get-url", "--all", "origin"}, {"remote", "get-url", "--push", "--all", "origin"}} {
		u, err := r.text(ctx, args...)
		if err != nil {
			return repository{}, err
		}
		suffix := strings.TrimPrefix(c.GitOps.Repository, "ssh://git@")
		if u != c.GitOps.Repository && u != "https://"+suffix {
			return repository{}, errors.New("origin must match the configured GitOps repository for both fetch and push")
		}
	}
	if err := r.clean(ctx, c); err != nil {
		return repository{}, err
	}
	return r, nil
}
func (r repository) clean(ctx context.Context, c intent.Config) error {
	branch, err := r.text(ctx, "symbolic-ref", "HEAD")
	if err != nil || branch == r.ref {
		return errors.New("use a source branch separate from the generated branch")
	}
	files, err := intent.ReadFiles(filepath.Join(r.dir, intent.RootFile))
	if err != nil {
		return err
	}
	source, err := files.Compile()
	if err != nil || !reflect.DeepEqual(source, c) {
		return errors.New("configuration changed during observation, rerun bootstrap")
	}
	tree, err := r.git(ctx, nil, "ls-tree", "-r", "-z", "--name-only", "HEAD", "--", intent.RootFile, "resources")
	if err != nil {
		return errors.New("commit the instance before delivery")
	}
	tracked := map[string]bool{}
	for _, name := range strings.Split(string(tree), "\x00") {
		if name == "" || strings.HasSuffix(name, "/.gitkeep") {
			continue
		}
		tracked[name] = true
	}
	if len(tracked) != len(files) {
		return errors.New("commit the complete resource inventory before delivery")
	}
	for name, source := range files {
		data, e := r.git(ctx, nil, "cat-file", "blob", "HEAD:"+name)
		if e != nil || !bytes.Equal(source, data) {
			return errors.New("configuration differs from the committed Git object")
		}
		if !tracked[name] {
			return errors.New("uncommitted or ignored configuration file")
		}
	}
	if _, err = r.git(ctx, nil, "diff", "--quiet", "--no-ext-diff", "HEAD", "--", intent.RootFile, "resources"); err != nil {
		return errors.New("commit all configuration and resource edits before delivery")
	}
	return nil
}
func (r repository) reader() string {
	if r.readURL != "" {
		return r.readURL
	}
	return r.remote
}
func (r repository) head(ctx context.Context) (string, error) {
	line, err := r.text(ctx, "ls-remote", "--refs", r.reader(), r.ref)
	if err != nil {
		return "", err
	}
	if line == "" {
		return "", nil
	}
	oid, ref, ok := strings.Cut(line, "\t")
	if !ok || ref != r.ref || !gitOID.MatchString(oid) {
		return "", errors.New("unexpected generated branch response")
	}
	return oid, nil
}
func (r repository) previous(ctx context.Context, oid string) (map[string][]byte, error) {
	if !gitOID.MatchString(oid) {
		return nil, errors.New("invalid generated commit ID")
	}
	if _, err := r.text(ctx, "cat-file", "-e", oid+"^{commit}"); err != nil {
		if _, err = r.text(ctx, "fetch", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", r.reader(), r.ref); err != nil {
			return nil, err
		}
	}
	entries, err := r.text(ctx, "ls-tree", "--name-only", oid)
	if err != nil || entries != "chomage.json\nkustomization.yaml\nresources.yaml" {
		return nil, errors.New("refusing to overwrite an unrecognized Git tree")
	}
	out := map[string][]byte{}
	for _, name := range strings.Split(entries, "\n") {
		b, err := r.git(ctx, nil, "show", oid+":"+name)
		if err != nil {
			return nil, err
		}
		out[name] = b
	}
	return out, nil
}
func (r repository) plan(ctx context.Context, c intent.Config) (publication, error) {
	var p publication
	if c.GitOps == nil {
		return p, errors.New("missing GitOps settings")
	}
	rendered, err := applications.Render(c)
	if err != nil {
		return p, err
	}
	m := manifest{Schema: generator, Namespace: c.GitOps.WorkloadNamespace, Services: map[string]string{}, SHA256: fmt.Sprintf("%x", sha256.Sum256(rendered))}
	for n, s := range c.Services {
		m.Services[n] = s.Kind
	}
	metadata, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return p, err
	}
	p.files = map[string][]byte{"chomage.json": append(metadata, '\n'), "kustomization.yaml": []byte(kustomization), "resources.yaml": rendered}
	p.previous, err = r.head(ctx)
	if err != nil {
		return p, err
	}
	if p.previous == "" {
		p.changed = true
		return p, nil
	}
	previous, err := r.previous(ctx, p.previous)
	if err != nil {
		return p, err
	}
	var old manifest
	if json.Unmarshal(previous["chomage.json"], &old) != nil || old.Schema != generator || old.Namespace != m.Namespace || old.Services == nil ||
		old.SHA256 != fmt.Sprintf("%x", sha256.Sum256(previous["resources.yaml"])) || string(previous["kustomization.yaml"]) != kustomization {
		return p, errors.New("generated branch integrity check failed, preserve the current tree")
	}
	for name, kind := range old.Services {
		if !intent.Name(name) {
			return p, errors.New("invalid former service record")
		}
		s, ok := c.Services[name]
		if !ok && !slices.Contains(c.RetireServices, name) {
			return p, fmt.Errorf("service %s disappeared, explicitly declare retireServices before pruning", name)
		}
		if ok && s.Kind != kind {
			return p, errors.New("service kind change requires a migration")
		}
	}
	p.changed = !reflect.DeepEqual(previous, p.files)
	return p, nil
}
func (r repository) publish(ctx context.Context, p publication) (string, error) {
	head, err := r.head(ctx)
	if err != nil || head != p.previous {
		return "", errors.New("generated branch changed concurrently, rerun bootstrap")
	}
	if !p.changed {
		return p.previous, nil
	}
	var listing bytes.Buffer
	for _, name := range []string{"chomage.json", "kustomization.yaml", "resources.yaml"} {
		id, err := r.git(ctx, p.files[name], "hash-object", "-w", "--stdin")
		oid := strings.TrimSpace(string(id))
		if err != nil || !gitOID.MatchString(oid) {
			return "", errors.New("cannot store generated blob")
		}
		fmt.Fprintf(&listing, "100644 blob %s\t%s\n", oid, name)
	}
	tree, err := r.git(ctx, listing.Bytes(), "mktree")
	treeID := strings.TrimSpace(string(tree))
	if err != nil || !gitOID.MatchString(treeID) {
		return "", errors.New("cannot create generated Git tree")
	}
	args := []string{"commit-tree", treeID, "-m", "Reconcile generated Chomage applications"}
	if head != "" {
		args = append(args, "-p", head)
	}
	oid, err := r.text(ctx, args...)
	if err != nil || !gitOID.MatchString(oid) {
		return "", errors.New("cannot commit generated tree, check Git identity")
	}
	// No force, no checkout and no mutation of the operator's index.
	if _, err = r.text(ctx, "push", "--porcelain", r.remote, oid+":"+r.ref); err != nil {
		return "", err
	}
	verified, err := r.head(ctx)
	if err != nil || verified != oid {
		return "", errors.New("generated push unconfirmed, check the remote before retrying")
	}
	return oid, nil
}
