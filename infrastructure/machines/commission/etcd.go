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
	etcd, running := svcs["etcd"]
	if !ready {
		// In v1.14.8 ServiceController publishes only running services.
		// The separate service API below must confirm Preparing positively.
		if running || len(member) != 0 {
			return fmt.Errorf("%w, existing etcd service or member", ErrUnsafe)
		}
		return s.virgin()
	}
	if err := s.storage(false); err != nil {
		return err
	}
	if !running || !is(etcd.Running, true) || !is(etcd.Healthy, true) || !is(etcd.Unknown, false) || len(member) == 0 {
		return fmt.Errorf("%w, etcd health", ErrPending)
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
		return ErrIdentity
	}
	v := voters[0]
	if fmt.Sprintf("%016x", v.Id) != id || v.Hostname != s.m.Hostname || v.IsLearner || !slices.Equal(v.PeerUrls, []string{endpoint + ":2380"}) || !slices.Equal(v.ClientUrls, []string{endpoint + ":2379"}) {
		return fmt.Errorf("%w, expected one local etcd voter", ErrIdentity)
	}
	return nil
}

var memberID = regexp.MustCompile("^[0-9a-f]{16}$")

// Talos v1.14.8 stops waiting for an existing cluster after 30 minutes.
// Only this pre-start failure can follow the normal initial event sequence.
const joinTimeout = "Failed to run pre stage: failed to build initial etcd cluster: failed to build cluster arguments: 1 error(s) occurred:\n\ttimeout"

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
		if last.GetState() != "Failed" || last.GetMsg() != joinTimeout || !last.GetTs().IsValid() {
			return fmt.Errorf("%w, unexpected etcd failure", ErrUnsafe)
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
	// ServiceInfo returns events oldest first. talosctl reverses them for display.
	for i, e := range events {
		if !e.GetTs().IsValid() {
			return fmt.Errorf("%w, invalid service event timestamp", ErrUnsafe)
		}
		switch i {
		case 0:
			if e.State != "Starting" || e.Msg != "Starting service" {
				return fmt.Errorf("%w, unexpected starting event", ErrUnsafe)
			}
		case len(events) - 1:
			if e.State != "Preparing" || e.Msg != "Running pre state" {
				return fmt.Errorf("%w, unexpected preparing event", ErrUnsafe)
			}
		default:
			if e.State != "Waiting" || !strings.HasPrefix(e.Msg, "Waiting for ") {
				return fmt.Errorf("%w, unexpected waiting event", ErrUnsafe)
			}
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
