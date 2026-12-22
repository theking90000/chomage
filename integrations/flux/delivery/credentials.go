package delivery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/theking90000/chomage/configuration/intent"
	"golang.org/x/crypto/ssh"
)

var domainLabel = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

func validScope(c intent.Config) bool {
	if c.GitOps == nil || c.Validate() != nil {
		return false
	}
	if c.Charts == "" {
		return len(c.Applications) == 0
	}
	u, err := url.Parse(c.Charts)
	if err != nil || u.String() != c.Charts || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		n, e := strconv.ParseUint(port, 10, 16)
		if e != nil || n == 0 || strconv.FormatUint(n, 10) != port {
			return false
		}
	}
	host := u.Hostname()
	if addr, e := netip.ParseAddr(host); e == nil {
		return addr.String() == host && addr.Is6() == strings.HasPrefix(u.Host, "[")
	}
	if len(host) > 253 || strings.HasPrefix(u.Host, "[") {
		return false
	}
	for _, part := range strings.Split(host, ".") {
		if !domainLabel.MatchString(part) {
			return false
		}
	}
	return true
}

func privateFile(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.New("required delivery session file missing")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 65536 || info.Size() < 1 {
		return nil, errors.New("expected a private, bounded regular file in the delivery session")
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint64(st.Uid) != uint64(os.Geteuid()) || st.Nlink != 1 {
		return nil, errors.New("delivery file owner mismatch")
	}
	b, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || int64(len(b)) != info.Size() {
		clear(b)
		return nil, errors.New("could not read delivery file safely")
	}
	return b, nil
}

// deliveryScope is a value snapshot. A shared map or pointer in Config
// must not allow a changed destination to inherit a verified write.
type deliveryScope struct {
	cluster                                   intent.Cluster
	git                                       intent.GitOps
	revision, controlPlanes, charts, platform string
	declarations                              [sha256.Size]byte
}

func (k client) scope() (deliveryScope, error) {
	c := k.config
	if !validScope(c) || k.revision == "" {
		return deliveryScope{}, errors.New("verified control plane and delivery scope required")
	}
	// Validate requires at least one control plane and unique hardware UUIDs.
	// Bind every name to its UUID in sorted order, independent of the API in use.
	planes := c.ControlPlanes()
	for i, name := range planes {
		planes[i] = name + "=" + c.Machines[name].Identity.UUID
	}
	declarations, err := json.Marshal(struct {
		Applications     map[string]intent.Application
		Permissions      map[string]intent.Permission
		UpdatePolicies   map[string]intent.UpdatePolicy
		KubernetesAccess map[string]intent.KubernetesAccess
		Registries       map[string]intent.Registry
	}{c.Applications, c.Permissions, c.UpdatePolicies, c.KubernetesAccess, c.Registries})
	if err != nil {
		return deliveryScope{}, errors.New("invalid delivery declarations")
	}
	defer clear(declarations)
	return deliveryScope{
		cluster: c.Cluster, git: *c.GitOps, revision: k.revision, controlPlanes: strings.Join(planes, ","),
		charts: c.Charts, platform: c.PlatformRef(), declarations: sha256.Sum256(declarations),
	}, nil
}

// Snapshot the session before observing resources. A later source check
// cannot rebind the plan to a different target.
func (k *client) bindScope() error {
	var err error
	k.bound, err = k.scope()
	return err
}

func (k client) checkSource(ctx context.Context) error {
	if k.verifySource == nil {
		return errConcurrent
	}
	if err := k.checkScope(); err != nil {
		return err
	}
	if err := k.verifySource(ctx); err != nil {
		return err
	}
	return k.checkScope()
}

func (k client) checkScope() error {
	scope, err := k.scope()
	if err != nil || scope != k.bound {
		return errors.New("delivery scope changed or missing")
	}
	return k.credentials.checkFiles()
}

// The lock and file checks protect the ephemeral session projection.
// No file in this directory confers write authority.
type credentials struct {
	root                         *os.File
	identity, knownHosts, public []byte
	readerHash                   [sha256.Size]byte
	configDir                    string
}

func (a credentials) close() { _ = a.root.Close() }

func (a credentials) checkFiles() error {
	fail := errors.New("delivery session changed during reconciliation")
	if a.root == nil || sha256.Sum256(a.identity) != a.readerHash {
		return fail
	}
	dir, err := os.Lstat(a.configDir)
	if err != nil || !dir.IsDir() || dir.Mode().Perm() != 0700 {
		return fail
	}
	locked, err := a.root.Stat()
	if err != nil || !os.SameFile(dir, locked) {
		return fail
	}
	for name, want := range map[string][]byte{"known_hosts": a.knownHosts, "git-reader.pub": a.public} {
		actual, err := privateFile(filepath.Join(a.configDir, name))
		equal := err == nil && bytes.Equal(want, actual)
		clear(actual)
		if !equal {
			return fail
		}
	}
	return nil
}

func lockCredentials(c intent.Config, dir string, reader, hosts []byte) (credentials, error) {
	var a credentials
	if !validScope(c) || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return a, errors.New("expected a bound instance, canonical chart scope and private session")
	}
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return a, errors.New("private delivery session unavailable")
	}
	closed := true
	defer func() {
		if closed {
			_ = f.Close()
		}
	}()
	info, err := f.Stat()
	if err != nil || info.Mode().Perm() != 0700 {
		return a, errors.New("expected delivery directory with permissions 0700")
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint64(st.Uid) != uint64(os.Geteuid()) {
		return a, errors.New("delivery directory owner mismatch")
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return a, errors.New("another reconciliation is running for this cluster")
	}
	key, err := ssh.ParsePrivateKey(reader)
	if err != nil || key.PublicKey().Type() != ssh.KeyAlgoED25519 || !bytes.HasPrefix(reader, []byte("-----BEGIN OPENSSH PRIVATE KEY-----\n")) {
		return credentials{}, errors.New("missing dedicated deploy identity")
	}
	a = credentials{root: f, configDir: dir, identity: reader, knownHosts: hosts,
		readerHash: sha256.Sum256(reader), public: ssh.MarshalAuthorizedKey(key.PublicKey())}
	if err := a.checkFiles(); err != nil {
		return credentials{}, err
	}
	fields := strings.Fields(string(a.knownHosts))
	if len(fields) != 3 || fields[0] != c.GitOps.Host() || fields[1] != "ssh-ed25519" {
		return credentials{}, errors.New("expected a dedicated pinned Git SSH host key")
	}
	closed = false
	return a, nil
}
