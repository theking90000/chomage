package commission

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

type service struct{ Running, Healthy, Unknown *bool }
type etcdSpec struct {
	Name                  string
	AdvertisedAddresses   []string
	ListenPeerAddresses   []string
	ListenClientAddresses []string
	ExtraArgs             map[string]json.RawMessage
}

func (s *session) etcd(ready bool) error {
	spec, err := one[etcdSpec](s, specs, "etcd")
	if err != nil {
		return err
	}
	if spec.Name != s.m.Hostname || !slices.Equal(spec.AdvertisedAddresses, []string{s.m.nodeIP}) || len(spec.ExtraArgs) != 0 {
		return fmt.Errorf("%w, etcd identity or arguments", ErrIdentity)
	}
	// With explicit listenSubnets, Talos v1.14.8 prepends loopback to
	// clients only. Peer listeners must bind exclusively to the tunnel.
	if s.m.tunnel != nil && (!slices.Equal(spec.ListenPeerAddresses, []string{s.m.nodeIP}) ||
		!slices.Equal(spec.ListenClientAddresses, []string{"127.0.0.1", s.m.nodeIP})) {
		return fmt.Errorf("%w, etcd tunnel listeners", ErrIdentity)
	}
	svcs, err := list[service](s, services)
	if err != nil {
		return err
	}
	if !is(svcs["apid"].Running, true) {
		return ErrEvidence
	}
	member, err := list[struct{ MemberID string }](s, members)
	if err != nil {
		return err
	}
	etcd, present := svcs["etcd"]
	if !ready && (is(etcd.Running, true) || len(member) != 0) {
		return ErrEtcdActive
	}
	if err := s.status(ready); err != nil {
		return err
	}
	if !ready {
		if present {
			return fmt.Errorf("%w, unexpected etcd service record", ErrUnsafe)
		}
		return s.virgin()
	}
	if err := s.storage(false); err != nil {
		return err
	}
	if !is(etcd.Running, true) || !is(etcd.Healthy, true) || !is(etcd.Unknown, false) || len(member) == 0 {
		return fmt.Errorf("%w, expected healthy etcd with a local member, running %t, healthy %t, members %d", ErrPending, is(etcd.Running, true), is(etcd.Healthy, true), len(member))
	}
	id := member["local"].MemberID
	if len(member) != 1 || !memberID.MatchString(id) || id == "0000000000000000" {
		return ErrEvidence
	}
	voters, err := s.voters()
	if err != nil {
		return err
	}
	endpoint := "https://" + s.m.nodeIP
	if len(voters) != 1 || voters[0] == nil {
		return fmt.Errorf("%w, expected one etcd voter, observed %d", ErrIdentity, len(voters))
	}
	v := voters[0]
	if fmt.Sprintf("%016x", v.Id) != id || v.Hostname != s.m.Hostname || v.IsLearner || !slices.Equal(v.PeerUrls, []string{endpoint + ":2380"}) || !slices.Equal(v.ClientUrls, []string{endpoint + ":2379"}) {
		return fmt.Errorf("%w, expected one local etcd voter", ErrIdentity)
	}
	return nil
}

var memberID = regexp.MustCompile("^[0-9a-f]{16}$")

func (s *session) virgin() error {
	svc, err := s.serviceInfo()
	if err != nil {
		return err
	}
	if svc.GetId() != "etcd" {
		return fmt.Errorf("%w, unexpected service identity", ErrUnsafe)
	}
	events := svc.Events.GetEvents()
	switch svc.State {
	case "Waiting", "Starting":
		return fmt.Errorf("%w, etcd startup", ErrPending)
	case "Preparing":
	case "Failed":
		if len(events) == 0 {
			return ErrUnsafe
		}
		last := events[len(events)-1]
		// Talos has no typed reason for the initial join timeout. Reject
		// unrelated failures even when the data directory looks empty.
		stage, cause, _ := strings.Cut(last.GetMsg(), "\n")
		if last.GetState() != "Failed" || !last.GetTs().IsValid() ||
			!strings.HasPrefix(stage, "Failed to run pre stage: failed to build initial etcd cluster:") ||
			!strings.HasSuffix(stage, "1 error(s) occurred:") || strings.TrimSpace(cause) != "timeout" {
			return fmt.Errorf("%w, etcd failed outside the initial join timeout", ErrUnsafe)
		}
		events = events[:len(events)-1]
	default:
		return fmt.Errorf("%w, unexpected service state", ErrUnsafe)
	}
	if !svc.Health.GetUnknown() || svc.Health.Healthy || svc.Health.LastMessage != "" && svc.Health.LastMessage != "Unknown" {
		return fmt.Errorf("%w, unexpected service health", ErrUnsafe)
	}
	if len(events) < 2 || len(events) > 64 {
		return fmt.Errorf("%w, unexpected service event count", ErrUnsafe)
	}
	// Use typed states, not the wording of startup messages. Reject evidence
	// of a previous dispatch or progression past the initial pre-start phase.
	for i, e := range events {
		if !e.GetTs().IsValid() {
			return fmt.Errorf("%w, invalid service event timestamp", ErrUnsafe)
		}
		if e.Msg == "Bootstrap requested" || e.Msg == "Creating service runner" {
			return fmt.Errorf("%w, previous etcd startup attempt", ErrUnsafe)
		}
		want := "Waiting"
		if i == 0 {
			want = "Starting"
		} else if i == len(events)-1 {
			want = "Preparing"
		}
		if e.State != want {
			return fmt.Errorf("%w, expected %s at etcd event %d", ErrUnsafe, want, i+1)
		}
	}
	if err := s.storage(svc.State == "Failed"); err != nil {
		return err
	}
	// The listing root can follow a symlink. Verify the parent entry first.
	parent, err := s.files("/var/lib")
	if err != nil {
		return ErrPending
	}
	if len(parent) == 0 || parent[0].GetRelativeName() != "." {
		return fmt.Errorf("%w, invalid /var/lib listing", ErrUnsafe)
	}
	found := false
	for _, f := range parent {
		switch f.GetRelativeName() {
		case "etcd.snapshot":
			return fmt.Errorf("%w, snapshot exists", ErrUnsafe)
		case "etcd":
			if found || !os.FileMode(f.Mode).IsDir() || f.Link != "" {
				return fmt.Errorf("%w, invalid etcd directory entry", ErrUnsafe)
			}
			found = true
		}
	}
	if !found {
		return fmt.Errorf("%w, missing etcd directory", ErrUnsafe)
	}
	entries, err := s.files("/var/lib/etcd")
	if err != nil {
		return ErrPending
	}
	if len(entries) != 1 || entries[0].GetRelativeName() != "." {
		return fmt.Errorf("%w, etcd directory not empty or incomplete listing", ErrUnsafe)
	}
	f := entries[0]
	if os.FileMode(f.Mode) != os.ModeDir|0700 || f.Uid != 60 || f.Gid != 60 || f.Link != "" || f.Size < 0 || f.Modified <= 0 {
		return fmt.Errorf("%w, unexpected etcd directory metadata", ErrUnsafe)
	}
	for _, a := range f.Xattrs {
		if a.Name == "security.selinux" && string(bytes.Trim(a.Data, "\x00\n")) != "system_u:object_r:etcd_data_t:s0" {
			return fmt.Errorf("%w, unexpected etcd SELinux label", ErrUnsafe)
		}
	}
	return nil
}
