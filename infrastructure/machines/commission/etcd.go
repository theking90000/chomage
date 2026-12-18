package commission

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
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
			return ErrUnsafe
		}
		return s.virgin()
	}
	if !running || !is(etcd.Running, true) || !is(etcd.Healthy, true) || !is(etcd.Unknown, false) || len(member) == 0 {
		return fmt.Errorf("%w, etcd health", ErrPending)
	}
	id := member["local"].MemberID
	if len(member) != 1 || !memberID.MatchString(id) || id == "0000000000000000" {
		return ErrEvidence
	}
	b, err := s.talos("etcd", "members")
	if err != nil {
		return err
	}
	lines := strings.SplitN(strings.TrimSuffix(string(b), "\n"), "\n", 3)
	endpoint := "https://" + s.m.nodeIP
	if len(lines) != 2 || fields(lines[0]) != "NODE ID HOSTNAME PEER URLS CLIENT URLS LEARNER" ||
		!slices.Equal(strings.Fields(lines[1]), []string{s.m.clientIP, id, s.m.Hostname, endpoint + ":2380", endpoint + ":2379", "false"}) {
		return fmt.Errorf("%w, expected one local etcd voter", ErrIdentity)
	}
	return nil
}

var memberID = regexp.MustCompile("^[0-9a-f]{16}$")

func fields(line string) string { return strings.Join(strings.Fields(line), " ") }

// Require the startup event before the join loop. "Creating service runner"
// is also Preparing, but at that point etcd can already be starting.
func preparing(ip string, b []byte) error {
	lines := strings.SplitN(strings.TrimSuffix(string(b), "\n"), "\n", 70)
	for i, line := range lines {
		lines[i] = fields(line)
	}
	if len(lines) < 5 || lines[0] != "NODE "+ip || lines[1] != "ID etcd" || lines[3] != "HEALTH ?" {
		return ErrUnsafe
	}
	switch lines[2] {
	case "STATE Waiting", "STATE Starting":
		return fmt.Errorf("%w, etcd startup", ErrPending)
	case "STATE Preparing":
	default:
		return ErrUnsafe
	}
	events := lines[4:]
	if events[0] == "LAST HEALTH MESSAGE Unknown" {
		events = events[1:]
	}
	if len(events) < 2 || len(events) > 64 {
		return ErrUnsafe
	}
	for i, event := range events {
		idx := strings.LastIndex(event, " (")
		if idx < 0 || !strings.HasSuffix(event, " ago)") {
			return ErrUnsafe
		}
		if _, err := time.ParseDuration(strings.TrimSuffix(event[idx+2:], " ago)")); err != nil {
			return ErrUnsafe
		}
		message := event[:idx]
		switch i {
		case 0:
			if message != "EVENTS [Preparing]: Running pre state" {
				return ErrUnsafe
			}
		case len(events) - 1:
			if message != "[Starting]: Starting service" {
				return ErrUnsafe
			}
		default:
			if !strings.HasPrefix(message, "[Waiting]: Waiting for ") {
				return ErrUnsafe
			}
		}
	}
	return nil
}

func (s *session) parentDirectory() error {
	// Talos Walker follows a symlink at the root of a listing. A directory
	// filter applied from its parent uses lstat on the entry itself.
	for _, args := range [][]string{{"ls", "/var/lib"}, {"ls", "--type", "d", "/var/lib"}} {
		b, err := s.talos(args...)
		if err != nil {
			return err
		}
		entries := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
		if entries[0] != "." || !slices.Contains(entries, "etcd") || slices.Contains(entries, "etcd.snapshot") {
			return ErrUnsafe
		}
	}
	return nil
}

func (s *session) virgin() error {
	b, err := s.talos("service", "etcd", "status")
	if err != nil {
		return err
	}
	if err = preparing(s.m.clientIP, b); err != nil {
		return err
	}
	if err = s.parentDirectory(); err != nil {
		return err
	}
	// A successful listing must describe exactly one entry, the directory
	// itself. Reject symlinks, root-owned placeholders and any data, even
	// dotfiles. Never infer emptiness from a failed or blank command.
	b, err = s.talos("ls", "--long", "/var/lib/etcd")
	if err != nil {
		return err
	}
	lines := strings.SplitN(strings.TrimSuffix(string(b), "\n"), "\n", 3)
	if len(lines) != 2 || fields(lines[0]) != "NODE MODE UID GID SIZE(B) LASTMOD LABEL NAME" {
		return ErrUnsafe
	}
	row := strings.Fields(lines[1])
	if (len(row) != 9 && len(row) != 10) || row[0] != s.m.clientIP || row[1] != "drwx------" ||
		row[2] != "60" || row[3] != "60" || row[len(row)-1] != "." ||
		(len(row) == 10 && row[8] != "system_u:object_r:etcd_data_t:s0") {
		return ErrUnsafe
	}
	if _, err := strconv.ParseUint(row[4], 10, 64); err != nil {
		return ErrUnsafe
	}
	if _, err := time.Parse("Jan 2 15:04:05", strings.Join(row[5:8], " ")); err != nil {
		return ErrUnsafe
	}
	return nil
}
