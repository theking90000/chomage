package profile

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"syscall"

	"filippo.io/age"
	"golang.org/x/crypto/ssh"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/recovery"
)

const bundle = "recovery/instance.age"
const github = "github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl\n"

func wipe(files map[string][]byte) {
	for _, b := range files {
		clear(b)
	}
}

func config(root string) (intent.Config, error) {
	f, err := intent.ReadFiles(filepath.Join(root, intent.RootFile))
	if err != nil {
		return intent.Config{}, err
	}
	return f.Draft()
}

func sshPair(files map[string][]byte, name string) error {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return errors.New("unable to generate SSH key")
	}
	defer clear(priv)
	key, err := ssh.MarshalPrivateKey(priv, "chomage-"+name)
	if err != nil {
		return errors.New("cannot serialize SSH identity")
	}
	pub, err := ssh.NewPublicKey(priv.Public())
	if err != nil {
		return errors.New("cannot serialize SSH public key")
	}
	files[name] = pem.EncodeToMemory(key)
	files[name+".pub"] = ssh.MarshalAuthorizedKey(pub)
	return nil
}

func fresh(c intent.Config, files map[string][]byte) error {
	if files["sops.agekey"] == nil {
		id, err := age.GenerateX25519Identity()
		if err != nil {
			return errors.New("cannot generate SOPS identity")
		}
		files["sops.agekey"] = []byte(id.String() + "\n")
	}
	if c.GitOps != nil {
		if files["flux"] == nil && files["flux.pub"] == nil {
			if err := sshPair(files, "flux"); err != nil {
				return err
			}
		}
		if c.GitOps.Host() == "github.com" && files["known_hosts"] == nil {
			files["known_hosts"] = []byte(github)
		}
	}
	files["authority.json"] = authority(c)
	return nil
}

func unlock(root string, c intent.Config, mode string, create bool) (lockbox, map[string][]byte, error) {
	k, files, err := openArchive(root, c, mode, create)
	if err != nil {
		return lockbox{}, nil, err
	}
	if err := validateClients(c, files); err != nil {
		wipe(files)
		return lockbox{}, nil, err
	}
	return k, files, nil
}

// openArchive verifies archive custody, trust anchors, signers and policy.
// Both callers validate the clients separately. Only Reissue accepts
// historically valid clients, and only for offline replacement.
func openArchive(root string, c intent.Config, mode string, create bool) (lockbox, map[string][]byte, error) {
	dir := filepath.Join(root, "recovery")
	if info, e := os.Lstat(dir); e == nil && !info.IsDir() || e != nil && !errors.Is(e, os.ErrNotExist) {
		return lockbox{}, nil, errors.New("recovery must be a real directory")
	}
	path := filepath.Join(root, bundle)
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) && create {
		if mode == "" {
			mode = "key"
		}
		k, err := keys(root, c.Cluster.Name, mode, true)
		return k, map[string][]byte{}, err
	}
	cipher, err := read(path, recovery.MaxCiphertext, false)
	if err != nil {
		return lockbox{}, nil, errors.New("encrypted recovery/instance.age unavailable, provide dedicated TALOSCONFIG and KUBECONFIG or check out the complete instance")
	}
	expected := "key"
	if bytes.HasPrefix(cipher, []byte("age-encryption.org/v1\n-> scrypt ")) {
		expected = "passphrase"
	}
	if mode != "" && mode != expected {
		return lockbox{}, nil, errors.New("use the current recovery mode to open an existing bundle")
	}
	k, err := keys(root, c.Cluster.Name, expected, false)
	if err != nil {
		return lockbox{}, nil, err
	}
	files, err := recovery.Open(c.Cluster.Name, cipher, k.identity)
	if err != nil {
		return lockbox{}, nil, err
	}
	if create && c.Cluster.Trust != (intent.Trust{}) && files["talosconfig"] == nil && files["talos-secrets.yaml"] == nil {
		draft := c
		draft.Cluster.Trust = intent.Trust{}
		if bytes.Equal(files["authority.json"], authority(draft)) {
			files["authority.json"] = authority(c)
		}
	}
	if err = validateCustody(c, files); err != nil {
		wipe(files)
		return lockbox{}, nil, err
	}
	if err = enrollment(root, files, false); err != nil {
		wipe(files)
		return lockbox{}, nil, err
	}
	if err = separate(k, files); err != nil {
		wipe(files)
		return lockbox{}, nil, err
	}
	expectedPolicy, err := policy(files["sops.agekey"])
	actual, e := read(filepath.Join(root, ".sops.yaml"), 16384, false)
	if err != nil || e != nil || !bytes.Equal(actual, expectedPolicy) {
		wipe(files)
		return lockbox{}, nil, errors.New("public SOPS policy does not match the encrypted recovery identity")
	}
	return k, files, nil
}

func privateProfile(files map[string][]byte) map[string][]byte {
	// A routine recovery never materializes the cluster's signing authority.
	p := maps.Clone(files)
	delete(p, "talos-secrets.yaml")
	delete(p, "authority.json")
	return p
}

func persist(root string, c intent.Config, k lockbox, files map[string][]byte) error {
	if err := validate(c, files); err != nil {
		return err
	}
	if err := separate(k, files); err != nil {
		return err
	}
	cipher, err := recovery.Seal(c.Cluster.Name, files, k.recipient)
	if err != nil {
		return err
	}
	checked, err := recovery.Open(c.Cluster.Name, cipher, k.identity)
	defer wipe(checked)
	if err != nil || !maps.EqualFunc(checked, files, bytes.Equal) {
		return errors.New("recovery self-check failed")
	}
	p, err := policy(files["sops.agekey"])
	if err != nil {
		return err
	}
	sopsPath := filepath.Join(root, ".sops.yaml")
	if _, err = os.Lstat(sopsPath); errors.Is(err, os.ErrNotExist) {
		if err = exclusive(sopsPath, p); err != nil {
			return err
		}
	} else if b, e := read(sopsPath, 16384, false); e != nil || !bytes.Equal(p, b) {
		return errors.New("refusing to replace an existing SOPS policy")
	}
	dir := filepath.Join(root, "recovery")
	if err = os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return errors.New("cannot create recovery directory")
	}
	df, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return errors.New("invalid recovery directory")
	}
	defer df.Close()
	f, err := os.CreateTemp(dir, ".sealed-")
	if err != nil {
		return errors.New("cannot write encrypted recovery material")
	}
	defer os.Remove(f.Name())
	n, werr := f.Write(cipher)
	serr := f.Sync()
	cerr := f.Close()
	if n != len(cipher) || errors.Join(werr, serr, cerr) != nil {
		return errors.New("incomplete encrypted write, preserving previous bundle")
	}
	if os.Rename(f.Name(), filepath.Join(root, bundle)) != nil || df.Sync() != nil {
		return errors.New("cannot confirm publishing the encrypted bundle, check the filesystem")
	}
	return nil
}

// Setup is the initializer callback. A new instance cannot inherit a different
// profile which happens to use the same short name.
func Setup(ctx context.Context, root, name, mode string) error {
	return SetupWithWriter(ctx, root, name, mode, false)
}

func SetupWithWriter(ctx context.Context, root, name, mode string, writer bool) error {
	return Initialize(ctx, root, name, mode, InitialKeys{Dashboard: writer})
}

// InitialKeys selects distinct repository-scoped roles. HostKey is the public
// Ed25519 host line from a trusted source, without the hostname.
type InitialKeys struct {
	Dashboard, Publisher bool
	HostKey              string
}

// Initialize runs under the initializer's exclusive checkout lock.
func Initialize(ctx context.Context, root, name, mode string, auth InitialKeys) error {
	c, err := config(root)
	if err != nil || c.Cluster.Name != name {
		return errors.New("invalid template")
	}
	dir, err := Directory(name)
	if err != nil {
		return err
	}
	if err = outside(root, dir); err != nil {
		return err
	}
	if _, err = os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		return errors.New("profile already exists, preserve it and use a distinct name or XDG_CONFIG_HOME")
	}
	k, files, err := unlock(root, c, mode, true)
	if err != nil {
		return err
	}
	defer wipe(files)
	if err = sshPair(files, "ssh"); err != nil {
		return err
	}
	if auth.HostKey != "" {
		if c.GitOps == nil {
			return errors.New("a Git host key requires a repository")
		}
		files["known_hosts"] = []byte(c.GitOps.Host() + " " + auth.HostKey + "\n")
		if !matchHost(c.GitOps.Host(), files["known_hosts"]) {
			return errors.New("invalid or untrusted Git host key")
		}
	}
	if auth.Publisher {
		if c.GitOps == nil || (c.GitOps.Host() != "github.com" && files["known_hosts"] == nil) {
			return errors.New("a pinned SSH Git repository is required for the publisher")
		}
		if err = sshPair(files, "git-writer"); err != nil {
			return err
		}
	}
	if auth.Dashboard {
		if c.GitOps == nil {
			return errors.New("a dashboard writer requires GitOps")
		}
		if err = sshPair(files, "dashboard-writer"); err != nil {
			return err
		}
	}
	if err = fresh(c, files); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = persist(root, c, k, files); err != nil {
		return err
	}
	if err = enrollment(root, files, true); err != nil {
		return err
	}
	return recovery.Install(dir, privateProfile(files))
}

func lock(dir string) (*os.File, error) {
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, errors.New("cannot access the profile directory")
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return nil, errors.New("a conflicting operation is running")
	}
	return f, nil
}

type Options struct {
	Mode            string
	IncludePlatform bool
	Signers         io.Reader
	GenerateWriter  string
	GenerateSSH     bool
}

func Seal(ctx context.Context, root string, opts Options) error {
	guard, err := lock(root)
	if err != nil {
		return err
	}
	defer guard.Close()
	c, err := config(root)
	if err != nil {
		return err
	}
	name := c.Cluster.Name
	dir, err := Directory(name)
	if err != nil {
		return err
	}
	if err = outside(root, dir); err != nil {
		return err
	}
	if err = privateDir(dir); err != nil {
		return err
	}
	f, err := lock(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	k, files, err := unlock(root, c, opts.Mode, true)
	if err != nil {
		return err
	}
	defer wipe(files)
	before := maps.Clone(files)
	for _, key := range []string{"sops.agekey", "flux", "flux.pub", "known_hosts", "talosconfig", "kubeconfig", "dashboard-writer", "dashboard-writer.pub", "git-writer", "git-writer.pub", "ssh", "ssh.pub", "ssh_known_hosts", "wireguard.json"} {
		path := filepath.Join(dir, key)
		if _, e := os.Lstat(path); errors.Is(e, os.ErrNotExist) {
			continue
		}
		data, err := read(path, recovery.MaxFile, true)
		if err != nil {
			return fmt.Errorf("unsafe profile file %s, %w", key, err)
		}
		if prev, ok := files[key]; ok && !bytes.Equal(data, prev) {
			clear(data)
			return fmt.Errorf("local %s differs from the verified bundle, preserve both before rotation", key)
		}
		files[key] = data
	}
	if opts.IncludePlatform {
		for field, key := range map[string]string{"TALOSCONFIG": "talosconfig", "KUBECONFIG": "kubeconfig"} {
			path := os.Getenv(field)
			if !filepath.IsAbs(path) || outside(root, path) != nil {
				return fmt.Errorf("supply a dedicated private %s outside the checkout", field)
			}
			data, err := read(path, recovery.MaxFile, true)
			if err != nil {
				return fmt.Errorf("invalid %s file", field)
			}
			if prev, ok := files[key]; ok && !bytes.Equal(data, prev) {
				clear(data)
				return errors.New("refusing to replace a different access profile")
			}
			files[key] = data
		}
	}
	if opts.Signers != nil {
		data, err := io.ReadAll(io.LimitReader(opts.Signers, recovery.MaxFile+1))
		if err != nil || len(data) == 0 || len(data) > recovery.MaxFile {
			return errors.New("missing or oversized Talos secrets export")
		}
		if prev, ok := files["talos-secrets.yaml"]; ok && !bytes.Equal(data, prev) {
			clear(data)
			return errors.New("refusing to replace different cluster signers")
		}
		files["talos-secrets.yaml"] = data
	}
	if c.Cluster.Trust != (intent.Trust{}) && files["talosconfig"] == nil {
		return errors.New("a bound instance needs the explicit credential pair, use --include-platform")
	}
	if opts.GenerateSSH && files["ssh"] == nil && files["ssh.pub"] == nil {
		if err = sshPair(files, "ssh"); err != nil {
			return err
		}
	}
	if w := opts.GenerateWriter; w != "" {
		if c.GitOps == nil || (w != "dashboard-writer" && w != "git-writer") {
			return errors.New("select a GitOps instance and a dedicated writer role")
		}
		if files[w] == nil && files[w+".pub"] == nil {
			if err = sshPair(files, w); err != nil {
				return err
			}
		}
	}
	if err = fresh(c, files); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = validate(c, files); err != nil {
		return err
	}
	if !maps.EqualFunc(files, before, bytes.Equal) {
		if err = persist(root, c, k, files); err != nil {
			return err
		}
	}
	if err = enrollment(root, files, true); err != nil {
		return err
	}
	// Preserve already-present, verified bytes during adoption. If interrupted,
	// the authenticated bundle is complete and rerunning fills only missing files.
	for key, data := range privateProfile(files) {
		p := filepath.Join(dir, key)
		if _, e := os.Lstat(p); errors.Is(e, os.ErrNotExist) {
			if err = exclusive(p, data); err != nil {
				return err
			}
		}
	}
	return recovery.Install(dir, privateProfile(files))
}

type Summary struct{ Platform, Signers, Flux, Dashboard, Publisher, MachineSSH bool }

func Check(root string, install bool) (Summary, error) { return check(root, install, false) }
func check(root string, install, requirePlatform bool) (Summary, error) {
	c, err := config(root)
	if err != nil {
		return Summary{}, err
	}
	_, files, err := unlock(root, c, "", false)
	if err != nil {
		return Summary{}, err
	}
	defer wipe(files)
	s := Summary{
		Platform:   files["talosconfig"] != nil,
		Signers:    files["talos-secrets.yaml"] != nil,
		Flux:       files["flux"] != nil && files["known_hosts"] != nil,
		Dashboard:  files["dashboard-writer"] != nil,
		Publisher:  files["git-writer"] != nil,
		MachineSSH: files["ssh"] != nil,
	}
	if requirePlatform && !s.Platform {
		return Summary{}, errors.New("recovery is initialized but no cluster credentials have been sealed")
	}
	if install {
		dir, err := Directory(c.Cluster.Name)
		if err != nil {
			return Summary{}, err
		}
		if err = outside(root, dir); err != nil {
			return Summary{}, err
		}
		if err = recovery.Install(dir, privateProfile(files)); err != nil {
			return Summary{}, err
		}
	}
	return s, nil
}

// Hint prints canonical public keys only. Never echo a file or its comment.
func Hint(out io.Writer, name, mode string) {
	if mode == "key" {
		if p, err := keyPath(name); err == nil {
			fmt.Fprintf(out, "Keep a separate offline copy of the recovery key at %s\n", p)
		}
	}
	dir, err := Directory(name)
	if err != nil {
		return
	}
	for _, item := range []struct{ file, description string }{
		{"ssh", "Debian machines · recovery/machine.pub · add via the provider or authorized_keys"},
		{"flux", "Flux · add to the instance repository with read-only access"},
		{"git-writer", "Bootstrap publisher · add to the instance repository with write access"},
		{"dashboard-writer", "Dashboard · add to the instance repository with write access for web edits"},
	} {
		data, e := read(filepath.Join(dir, item.file+".pub"), 4096, true)
		if e != nil {
			continue
		}
		key, _, opts, rest, e := ssh.ParseAuthorizedKey(data)
		if e != nil || key.Type() != ssh.KeyAlgoED25519 || len(opts) > 0 || len(rest) > 0 {
			continue
		}
		fmt.Fprintf(out, "\n%s\n%s", item.description, ssh.MarshalAuthorizedKey(key))
	}
}

// Activate selects only a complete explicit pair or a dedicated profile under
// the current user configuration. This function runs once in the CLI process.
func Activate(path string, c intent.Config, allowRestore bool) error {
	t, k := os.Getenv("TALOSCONFIG"), os.Getenv("KUBECONFIG")
	if t != "" || k != "" {
		if t == "" || k == "" {
			return errors.New("set both TALOSCONFIG and KUBECONFIG or unset both for the dedicated profile")
		}
		return nil
	}
	dir, err := Directory(c.Cluster.Name)
	if err != nil {
		return err
	}
	root := filepath.Dir(path)
	if err = outside(root, dir); err != nil {
		return err
	}
	t, k = filepath.Join(dir, "talosconfig"), filepath.Join(dir, "kubeconfig")
	_, te := os.Lstat(t)
	_, ke := os.Lstat(k)
	if errors.Is(te, os.ErrNotExist) && errors.Is(ke, os.ErrNotExist) {
		if !allowRestore || filepath.Base(path) != intent.RootFile {
			return errors.New("no TALOSCONFIG or KUBECONFIG, use bootstrap recovery restore before planning")
		}
		_, e := check(root, true, true)
		if e != nil {
			return e
		}
	} else if te != nil || ke != nil {
		return errors.New("incomplete local platform credentials, preserve the profile and restore into a fresh XDG_CONFIG_HOME")
	}
	if err = os.Setenv("TALOSCONFIG", t); err != nil {
		return err
	}
	return os.Setenv("KUBECONFIG", k)
}
