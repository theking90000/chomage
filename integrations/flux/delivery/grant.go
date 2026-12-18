package delivery

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
)

// Grants are operator policy, outside the instance checkout. An edit to the
// Git configuration alone cannot grant access to another cluster or workload.
type Grant struct {
	Expires           time.Time `json:"expires"`
	SystemUID         string    `json:"systemUID"`
	Repository        string    `json:"repository"`
	Branch            string    `json:"branch"`
	SyncNamespace     string    `json:"syncNamespace"`
	WorkloadNamespace string    `json:"workloadNamespace"`
	HostKeysSHA256    string    `json:"hostKeysSHA256"`
	MachineUUID       string    `json:"machineUUID"`
}

func (g Grant) check(c intent.Config, now time.Time) error {
	if !now.Before(g.Expires) {
		return errors.New("delivery approval expired")
	}
	s := c.GitOps
	if s == nil || g.SystemUID != c.Cluster.Trust.SystemUID || g.Repository != s.Repository || g.Branch != s.Branch || g.SyncNamespace != s.SyncNamespace || g.WorkloadNamespace != s.WorkloadNamespace {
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
	if !ok || uint64(st.Uid) != uint64(os.Geteuid()) {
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
		Repository: s.Repository, Branch: s.Branch, SyncNamespace: s.SyncNamespace, WorkloadNamespace: s.WorkloadNamespace,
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
func acquire(c intent.Config) (approval, error) {
	dir, err := os.UserConfigDir()
	if err != nil || !filepath.IsAbs(dir) {
		return approval{}, errors.New("cannot locate user configuration directory")
	}
	return loadApproval(c, filepath.Join(dir, "chomage", c.Cluster.Name))
}
func loadApproval(c intent.Config, dir string) (approval, error) {
	var a approval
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
		d := json.NewDecoder(bytes.NewReader(b))
		d.DisallowUnknownFields()
		if d.Decode(&a.grant) != nil || d.Decode(new(any)) != io.EOF {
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
	a.identity, err = privateFile(filepath.Join(dir, "flux"))
	if err != nil || !bytes.HasPrefix(a.identity, []byte("-----BEGIN OPENSSH PRIVATE KEY-----\n")) {
		return approval{}, errors.New("missing dedicated deploy identity")
	}
	a.configDir = dir
	a.digest = sha256.Sum256(b)
	a.root = f
	closed = false
	return a, nil
}
