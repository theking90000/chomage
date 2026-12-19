package delivery

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
)

// Grants are operator policy, outside the instance checkout. An edit to the
// Git configuration alone cannot grant access to another cluster or workload.
type Grant struct {
	PlatformArtifact  string    `json:"platformArtifact,omitempty"`
	Expires           time.Time `json:"expires"`
	SystemUID         string    `json:"systemUID"`
	Repository        string    `json:"repository"`
	Branch            string    `json:"branch"`
	Charts            string    `json:"charts,omitempty"`
	SyncNamespace     string    `json:"syncNamespace"`
	WorkloadNamespace string    `json:"workloadNamespace"`
	HostKeysSHA256    string    `json:"hostKeysSHA256"`
	MachineUUID       string    `json:"machineUUID"`
}

var domainLabel = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

// Never normalize a policy or transfer its authority between repositories.
// In particular a missing charts field grants access to the core binding only.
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

func (g Grant) check(c intent.Config, now time.Time) error {
	if !now.Before(g.Expires) {
		return errors.New("delivery approval expired")
	}
	if !validScope(c) || g.Charts != c.Charts || g.PlatformArtifact != c.PlatformRef() {
		return errors.New("delivery approval must match the configured chart repository and platform artifact")
	}
	s := c.GitOps
	if g.SystemUID != c.Cluster.Trust.SystemUID || g.Repository != s.Repository || g.Branch != s.Branch || g.SyncNamespace != s.SyncNamespace || g.WorkloadNamespace != s.WorkloadNamespace {
		return errors.New("delivery grant does not cover this cluster, Git destination and namespace pair")
	}
	if !intent.UUID(g.MachineUUID) || !intent.Digest(g.HostKeysSHA256) {
		return errors.New("invalid trust anchors in delivery grant")
	}
	for _, n := range c.ControlPlanes() {
		if c.Machines[n].Identity.UUID == g.MachineUUID {
			return nil
		}
	}
	return errors.New("approved control plane is absent")
}

func privateFile(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.New("required delivery profile file missing")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 65536 || info.Size() < 1 {
		return nil, errors.New("expected a private, bounded regular file in the delivery profile")
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint64(st.Uid) != uint64(os.Geteuid()) || st.Nlink != 1 {
		return nil, errors.New("delivery file owner mismatch")
	}
	b, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || int64(len(b)) != info.Size() {
		return nil, errors.New("could not read delivery file safely")
	}
	return b, nil
}

type approval struct {
	root                 *os.File
	grant                Grant
	identity, knownHosts []byte
	configDir            string
	digest               [32]byte
	readOnly             bool
	oneRun               bool
	upgrade              *roleConsent
}

func (a approval) close() {
	clear(a.identity)
	if a.root != nil {
		_ = a.root.Close()
	}
}
func (a approval) authorizedOnce(c intent.Config) (approval, error) {
	if len(c.ControlPlanes()) == 0 || c.GitOps == nil {
		return a, errors.New("bound cluster required")
	}
	s := c.GitOps
	a.grant = Grant{
		Expires: time.Now().Add(5 * time.Minute), SystemUID: c.Cluster.Trust.SystemUID,
		Repository: s.Repository, Branch: s.Branch, Charts: c.Charts, PlatformArtifact: c.PlatformRef(), SyncNamespace: s.SyncNamespace, WorkloadNamespace: s.WorkloadNamespace,
		HostKeysSHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(a.knownHosts)),
		MachineUUID:    c.Machines[c.ControlPlanes()[0]].Identity.UUID,
	}
	a.readOnly = false
	a.oneRun = true
	return a, a.valid(c)
}

func (a approval) valid(c intent.Config) error {
	if a.readOnly {
		return errors.New("write approval unavailable, reviewed local delivery.json required for changes")
	}
	if err := a.grant.check(c, time.Now()); err != nil {
		return err
	}
	if err := a.checkFiles(); err != nil {
		return err
	}
	if a.oneRun {
		if _, err := os.Lstat(filepath.Join(a.configDir, "delivery.json")); !errors.Is(err, os.ErrNotExist) {
			return errors.New("a local delivery policy exists, review it before granting access")
		}
		return nil
	}
	b, err := privateFile(filepath.Join(a.configDir, "delivery.json"))
	if err != nil || sha256.Sum256(b) != a.digest {
		return errors.New("delivery grant changed during reconciliation")
	}
	return nil
}

func (a approval) checkFiles() error {
	fail := errors.New("delivery profile changed during reconciliation")
	if a.root == nil {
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
	for name, want := range map[string][]byte{"known_hosts": a.knownHosts, "git-reader": a.identity} {
		actual, err := privateFile(filepath.Join(a.configDir, name))
		equal := err == nil && bytes.Equal(want, actual)
		clear(actual)
		if !equal {
			return fail
		}
	}
	return nil
}

// Grant data is flat, with string values only. Reject duplicate keys,
// alternate casing and null values before decoding the expiry and anchors.
func decodeGrant(b []byte, g *Grant) bool {
	d := json.NewDecoder(bytes.NewReader(b))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		k, err := d.Token()
		if err != nil {
			return false
		}
		key, ok := k.(string)
		if !ok || seen[key] {
			return false
		}
		switch key {
		case "expires", "systemUID", "repository", "branch", "charts", "platformArtifact", "syncNamespace", "workloadNamespace", "hostKeysSHA256", "machineUUID":
		default:
			return false
		}
		seen[key] = true
		v, err := d.Token()
		if _, ok := v.(string); err != nil || !ok {
			return false
		}
	}
	return json.Unmarshal(b, g) == nil
}
func acquire(c intent.Config) (approval, error) {
	dir, err := os.UserConfigDir()
	if err != nil || !filepath.IsAbs(dir) {
		return approval{}, errors.New("cannot locate user configuration directory")
	}
	return loadApproval(c, filepath.Join(dir, "chomage", c.Cluster.Name))
}
func loadApproval(c intent.Config, dir string) (approval, error) {
	var a approval
	if !validScope(c) || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return a, errors.New("expected a bound instance, canonical chart scope and private profile")
	}
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return a, errors.New("private delivery profile unavailable")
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
	var b []byte
	grantPath := filepath.Join(dir, "delivery.json")
	if _, err = os.Lstat(grantPath); errors.Is(err, os.ErrNotExist) {
		a.readOnly = true
	} else {
		b, err = privateFile(grantPath)
		if err != nil {
			return a, err
		}
		if !decodeGrant(b, &a.grant) {
			return approval{}, errors.New("invalid delivery grant JSON")
		}
		a.readOnly = !time.Now().Before(a.grant.Expires)
		if !a.readOnly {
			if err = a.grant.check(c, time.Now()); err != nil {
				return approval{}, err
			}
		}
	}
	a.knownHosts, err = privateFile(filepath.Join(dir, "known_hosts"))
	if err != nil {
		return approval{}, err
	}
	if len(b) > 0 && fmt.Sprintf("sha256:%x", sha256.Sum256(a.knownHosts)) != a.grant.HostKeysSHA256 {
		return approval{}, errors.New("Git host key file changed")
	}
	fields := strings.Fields(string(a.knownHosts))
	if len(fields) != 3 || fields[0] != c.GitOps.Host() || fields[1] != "ssh-ed25519" {
		return approval{}, errors.New("expected a dedicated pinned Git SSH host key")
	}
	a.identity, err = privateFile(filepath.Join(dir, "git-reader"))
	if err != nil || !bytes.HasPrefix(a.identity, []byte("-----BEGIN OPENSSH PRIVATE KEY-----\n")) {
		return approval{}, errors.New("missing dedicated deploy identity")
	}
	a.configDir = dir
	a.digest = sha256.Sum256(b)
	a.root = f
	closed = false
	return a, nil
}
