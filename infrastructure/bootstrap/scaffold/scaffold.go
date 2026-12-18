// Package scaffold creates the initial declarative instance and its source commit.
package scaffold

import (
	"bufio"
	"bytes"
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"text/template"

	"filippo.io/age"
	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/integrations/recovery"
)

//go:embed template
var templates embed.FS

func (o options) render(source *intent.Config) (map[string][]byte, error) {
	repo, err := sshURL(o.repository)
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{
		"resources/machines/.gitkeep": {},
		"resources/services/.gitkeep": {},
	}
	paths := map[string]string{
		"README.md": "README.md", ".gitignore": "gitignore", ".gitattributes": "gitattributes",
		"examples/beacon.yaml": "examples/beacon.yaml", "examples/welcome.yaml": "examples/welcome.yaml",
	}
	if repo != "" {
		paths["deploy/kustomization.yaml"] = "deploy/kustomization.yaml"
		paths["deploy/inventory.yaml"] = "deploy/inventory.yaml"
	}
	for dst, src := range paths {
		b, err := templates.ReadFile("template/" + src)
		if err != nil {
			return nil, err
		}
		files[dst] = b
	}
	if source != nil {
		c := *source
		if repo != "" {
			c.GitOps = &intent.GitOps{Repository: repo, Branch: "main", SyncNamespace: "chomage-sync", WorkloadNamespace: "chomage-apps"}
			c.Services = map[string]intent.Service{}
		}
		split, err := intent.Split(c)
		if err != nil {
			return nil, err
		}
		maps.Copy(files, split)
	} else {
		t, err := template.ParseFS(templates, "template/chomage.yaml.tmpl")
		if err != nil {
			return nil, err
		}
		var yaml bytes.Buffer
		if err = t.Execute(&yaml, struct{ Name, Repository string }{o.name, repo}); err != nil {
			return nil, err
		}
		files[intent.RootFile] = yaml.Bytes()
	}
	return files, nil
}

func destination(dir string) (bool, error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !info.IsDir() {
		return false, errors.New("target must be a real directory, not a file or symlink")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, errors.New("cannot read the target directory")
	}
	if len(entries) == 0 {
		return false, nil
	}
	if len(entries) != 1 || entries[0].Name() != ".git" || !entries[0].IsDir() {
		return false, errors.New("refusing to overwrite an existing checkout, choose an empty directory or a new empty clone")
	}
	return true, nil
}

// Conversion must never look like a restore. Only the public configuration
// model is re-encoded. A protected instance needs its original recovery state.
func readSource(path string) (*intent.Config, error) {
	dir := filepath.Dir(path)
	for _, marker := range []string{".sops.yaml", "recovery"} {
		if _, err := os.Lstat(filepath.Join(dir, marker)); !errors.Is(err, os.ErrNotExist) {
			return nil, errors.New("source has recovery or encryption state, preserve the original checkout and recover its credentials")
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, "deploy")); !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("--from cannot copy an existing deploy tree, preserve the complete checkout")
	}
	// A standalone inline file can sit beside service inputs that the public
	// configuration parser does not load. Never discard those on conversion.
	inputs, err := os.ReadDir(filepath.Join(dir, "resources", "services"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("cannot establish whether the source has service inputs")
	}
	for _, file := range inputs {
		if file.Name() != ".gitkeep" || !file.Type().IsRegular() {
			return nil, errors.New("--from cannot copy existing service inputs, preserve the complete checkout")
		}
	}
	c, err := intent.Load(path)
	if err != nil {
		return nil, fmt.Errorf("invalid source instance, %w", err)
	}
	if c.GitOps != nil || len(c.Services) != 0 || len(c.RetireServices) != 0 {
		return nil, errors.New("source is missing its GitOps application tree, use the complete original checkout")
	}
	return &c, nil
}

func createFiles(root *os.Root, files map[string][]byte) error {
	for _, p := range slices.Sorted(maps.Keys(files)) {
		if err := root.MkdirAll(filepath.Dir(p), 0700); err != nil {
			return errors.New("cannot prepare the instance directories")
		}
		f, err := root.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return errors.New("cannot create an instance file exclusively, inspect the target")
		}
		_, writeErr := f.Write(files[p])
		closeErr := f.Close()
		if writeErr != nil || closeErr != nil {
			return errors.New("writing an instance file failed, inspect the target")
		}
	}
	return nil
}

// readBounded refuses special files, symlinks, replaced files and size changes.
func readBounded(root *os.Root, path string) ([]byte, error) {
	const limit = recovery.MaxCiphertext
	bad := errors.New("expected an ordinary, bounded generated file")
	info, err := root.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, bad
	}
	file, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, bad
	}
	defer file.Close()
	after, err := file.Stat()
	if err != nil || !os.SameFile(info, after) {
		return nil, bad
	}
	b, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(b)) != info.Size() {
		return nil, bad
	}
	return b, nil
}

func addRecovery(root *os.Root, files map[string][]byte) error {
	const bundle = "recovery/instance.age"
	dir, err := root.Lstat("recovery")
	if err != nil || !dir.IsDir() {
		return errors.New("recovery setup must create a dedicated recovery directory")
	}
	b, err := readBounded(root, bundle)
	if err != nil {
		return err
	}
	header, err := age.ExtractHeader(bytes.NewReader(b))
	// Setup owns authenticated encryption and verification. Refuse obvious
	// plaintext, a detached header or a truncated age nonce and tag.
	if err != nil || len(b) <= len(header)+32 || !bytes.HasPrefix(b, header) || privateMarker(b) {
		return errors.New("recovery output must be an encrypted age bundle")
	}
	sops, err := readBounded(root, ".sops.yaml")
	if err != nil {
		return err
	}
	var policy struct {
		Rules []struct {
			Path string `yaml:"path_regex"`
			Age  string `yaml:"age"`
		} `yaml:"creation_rules"`
	}
	d := yaml.NewDecoder(bytes.NewReader(sops))
	d.KnownFields(true)
	if len(sops) > 16<<10 || privateMarker(sops) || bytes.ContainsRune(sops, '#') ||
		d.Decode(&policy) != nil || d.Decode(new(any)) != io.EOF || len(policy.Rules) != 1 {
		return errors.New("expected one public SOPS creation rule")
	}
	rule := policy.Rules[0]
	if _, err := regexp.Compile(rule.Path); err != nil || rule.Path == "" {
		return errors.New("expected a valid SOPS path expression")
	}
	recipients, err := age.ParseRecipients(strings.NewReader(rule.Age))
	if err != nil || len(recipients) != 1 || strings.ContainsAny(rule.Age, " \t\r\n#") {
		return errors.New("expected one public SOPS age recipient")
	}
	for path := range profile.PublicKeys() {
		if _, e := root.Lstat(path); errors.Is(e, os.ErrNotExist) {
			continue
		}
		pub, e := readBounded(root, path)
		if e != nil || len(pub) > 512 || !profile.CanonicalPublic(pub) {
			return errors.New("expected a canonical Ed25519 public key for enrollment")
		}
		files[path] = pub
	}
	files[bundle] = b
	files[".sops.yaml"] = sops
	return nil
}

func privateMarker(b []byte) bool {
	return bytes.Contains(b, []byte("AGE-SECRET-KEY-")) || bytes.Contains(b, []byte("PRIVATE KEY"))
}

// Initialize prepares the repository locally. The first remote write happens
// only after a complete encrypted commit and explicit publication consent.
func Initialize(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) error {
	if len(args) == 1 && args[0] == "--resume" {
		return resume(ctx, in, out, errOut)
	}
	return run(ctx, args, in, out, errOut, nil, true)
}

type setupFunc func(context.Context, string, string, string, bool) error

func run(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer, setup setupFunc, offerWriter bool) error {
	o, err := parseOptions(args)
	if errors.Is(err, flag.ErrHelp) {
		_, err = io.WriteString(out, usage)
		return err
	}
	if err != nil {
		return err
	}
	if !offerWriter {
		if o.writer {
			return errors.New("dashboard writer generation is unavailable in this initializer")
		}
		o.writerSet = true
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	var source *intent.Config
	if o.from != "" {
		source, err = readSource(o.from)
		if err != nil {
			return err
		}
	}
	cloned, err := destination(o.dir)
	if err != nil {
		return err
	}
	g := gitRepo{dir: o.dir}
	var origin string
	if cloned {
		origin, err = g.inspectEmpty(ctx)
		if err != nil {
			return err
		}
	}
	questions := prompt{scanner: bufio.NewScanner(in), out: errOut}
	if err = o.complete(questions, origin, source); err != nil {
		return err
	}
	if err = o.gitIdentity(questions); err != nil {
		return err
	}
	if setup == nil {
		setup = func(ctx context.Context, dir, name, mode string, writer bool) error {
			err := profile.Initialize(ctx, dir, name, mode, profile.InitialKeys{Publisher: o.managed(), Dashboard: writer, HostKey: o.hostKey})
			if err != nil {
				fmt.Fprintln(errOut, err)
			}
			return err
		}
	}
	files, err := o.render(source)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = os.MkdirAll(o.dir, 0700); err != nil {
		return errors.New("cannot create the target directory")
	}
	root, err := os.OpenRoot(o.dir)
	if err != nil {
		return errors.New("cannot open the target directory")
	}
	defer root.Close()
	lock, err := root.Open(".")
	if err != nil {
		return errors.New("cannot lock the target directory")
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return errors.New("another initializer owns this directory")
	}
	if current, err := destination(o.dir); err != nil || current != cloned {
		return errors.New("target changed during initialization")
	}
	if err = g.prepare(ctx, cloned, origin, o.repository, o.push && !o.managed()); err != nil {
		return err
	}
	if err = createFiles(root, files); err != nil {
		return err
	}
	if o.recovery != "none" {
		if err = setup(ctx, o.dir, o.name, o.recovery, o.writer); err != nil {
			return errors.New("recovery initialization failed, no commit or push attempted, preserve any generated keys")
		}
		if err = addRecovery(root, files); err != nil {
			return err
		}
	}
	snapshot, err := intent.ReadFiles(filepath.Join(o.dir, intent.RootFile))
	if err != nil {
		return err
	}
	for path := range snapshot {
		if _, ok := files[path]; !ok {
			return errors.New("unexpected resource appeared during initialization, no commit attempted")
		}
	}
	if _, err = snapshot.Draft(); err != nil {
		return fmt.Errorf("invalid generated instance, %w", err)
	}
	for path, b := range files {
		current, err := readBounded(root, path)
		if err != nil || !bytes.Equal(b, current) {
			return errors.New("instance changed while generating the template, no commit attempted")
		}
	}
	oid, err := g.commit(ctx, o.repository, files)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Created the %s instance on local main.\n", o.name)
	if o.repository != "" {
		fmt.Fprintln(out, "The deploy/ Kustomization starts with an empty inventory. Add application manifests there.")
	}
	if o.recovery != "none" {
		profile.Hint(out, o.name, o.recovery)
		if o.writer {
			fmt.Fprintln(out, "Keep dashboard-writer.pub separate from the Flux reader.")
		}
	}
	if o.push {
		if o.managed() {
			if err = o.publish(ctx, questions, out, oid); err != nil {
				return err
			}
		} else if err = g.publish(ctx, o.repository, oid); err != nil {
			return err
		}
		fmt.Fprintln(out, "Verified the initial main commit on origin.")
	} else if o.managed() {
		fmt.Fprintln(out, "After adding the Git public keys, run bootstrap init --resume from this checkout to publish.")
	}
	if source == nil {
		fmt.Fprintln(out, "Draft only. Add verified trust anchors and machine resources before running bootstrap.")
	} else {
		fmt.Fprintln(out, "Converted public configuration only. Keep the original credentials and recovery material.")
	}
	if o.recovery == "none" {
		fmt.Fprintln(out, "Recovery is not configured.")
	}
	return nil
}
