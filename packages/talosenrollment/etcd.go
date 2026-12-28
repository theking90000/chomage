package talosenrollment

import (
	"context"
	"crypto/sha256"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/talos"
)

// Keep only public observations and digests for the cluster decision. Every
// declared member has a slot, including machines that could not be contacted.
type memberCheck struct {
	request
	machineRev                  revision
	boot, uuid, network, access string
	clusterID, etcdCA           string
	config                      [32]byte
	state                       talos.EtcdObservation
}

func (m *memberCheck) observeEtcd(ctx context.Context, t *target, client *talos.Client, o *talos.Observation) error {
	state, err := client.Etcd(ctx)
	if denied(err) {
		return blocked("read etcd on Machine/%s: access denied", m.Machine)
	}
	if err != nil {
		return unknown("observe etcd on Machine/%s: %v", m.Machine, err)
	}
	if state.Name != o.Hostname || state.Address.String() != t.node.Address {
		return blocked("etcd name or advertised WireGuard address differs on Machine/%s", m.Machine)
	}
	docs, err := parse(o.Active)
	if err != nil {
		return err
	}
	m.clusterID = text(docs.find("DiscoveryIdentityConfig", ""), "clusterID")
	m.etcdCA = text(child(docs.find("EtcdCAConfig", ""), "issuingCA"), "cert")
	m.machineRev, m.boot, m.uuid = t.machineRev, o.BootID, o.UUID
	m.network, m.access = t.node.Revision, t.accessFrom
	m.config, m.state = sha256.Sum256(o.Active), state
	return nil
}

// An existing cluster, including an unhealthy one, is never a bootstrap
// candidate. A healthy local list must corroborate every other voter's ID,
// advertised URLs, leader and term. Talos queries the local etcd with a leader.
func needsBootstrap(group []*memberCheck) (bool, error) {
	if len(group) == 0 {
		return false, unknown("no declared etcd members")
	}
	first := group[0]
	hosts := make(map[string]bool)
	voters := make(map[uint64]*memberCheck)
	for _, m := range group {
		s := m.state
		if m.boot == "" {
			return false, unknown("waiting for verified etcd configuration on Machine/%s", m.Machine)
		}
		if m.clusterID == "" || m.clusterID != first.clusterID || m.etcdCA == "" || m.etcdCA != first.etcdCA ||
			m.selection.Etcd != first.selection.Etcd || m.network != first.network || m.access != first.access || hosts[m.uuid] {
			return false, blocked("conflicting etcd identity or network on Machine/%s", m.Machine)
		}
		hosts[m.uuid] = true
		switch {
		case s.Leaving || s.Phase == "leaving" || s.Phase == "left":
			return false, blocked("Machine/%s is leaving or has left etcd", m.Machine)
		case s.BootstrapRequested:
			return false, unknown("bootstrap already requested on Machine/%s", m.Machine)
		case s.Failed:
			return false, unknown("etcd membership controller reports an error on Machine/%s", m.Machine)
		case s.Phase == "joining" && s.MemberID == 0 && s.Empty:
			continue
		case s.Phase == "joining":
			return false, unknown("etcd on Machine/%s is joining with prior membership, data or a recovery snapshot", m.Machine)
		case s.Phase != "member" || s.MemberID == 0:
			return false, unknown("waiting for an etcd voter on Machine/%s (phase %s)", m.Machine, s.Phase)
		case voters[s.MemberID] != nil:
			return false, blocked("duplicate etcd member identity on Machine/%s", m.Machine)
		}
		voters[s.MemberID] = m
	}
	if len(voters) == 0 {
		return true, nil
	}
	if len(voters) != len(group) {
		return false, unknown("waiting for additional members to join the existing etcd cluster")
	}
	for _, m := range group {
		s := m.state
		if s.Term == 0 || s.Term != first.state.Term || s.Leader != first.state.Leader || voters[s.Leader] == nil {
			return false, unknown("etcd voters do not confirm a common leader and term on Machine/%s", m.Machine)
		}
		seen := map[uint64]bool{}
		for _, peer := range s.Members {
			v := voters[peer.ID]
			if v == nil || seen[peer.ID] {
				return false, blocked("unexpected etcd membership on Machine/%s, preserving existing members", m.Machine)
			}
			seen[peer.ID] = true
			url := "https://" + v.state.Address.String()
			if peer.Name != v.state.Name || peer.Learner || !slices.Equal(peer.PeerURLs, []string{url + ":2380"}) ||
				!slices.Equal(peer.ClientURLs, []string{url + ":2379"}) {
				return false, blocked("etcd voter or endpoint mismatch for Machine/%s", v.Machine)
			}
		}
		if len(seen) != len(voters) {
			return false, unknown("incomplete etcd voting membership on Machine/%s", m.Machine)
		}
	}
	return false, nil
}

func (r *reconciler) reconcileEtcd(ctx context.Context, cluster string, group []*memberCheck) error {
	bootstrap, err := needsBootstrap(group)
	if err != nil {
		return err
	}
	if !bootstrap {
		delete(r.uncertain, cluster)
		return nil
	}
	if machine := r.uncertain[cluster]; machine != "" {
		return unknown("unconfirmed bootstrap on Machine/%s, no further dispatch in this run", machine)
	}
	slices.SortFunc(group, func(a, b *memberCheck) int { return strings.Compare(a.Machine, b.Machine) })
	// Recheck the selected host last and send on that exact authenticated
	// connection. No alternate target is tried after a failed observation.
	for i := len(group) - 1; i >= 0; i-- {
		if err := r.confirmEmpty(ctx, cluster, group, group[i]); err != nil {
			return err
		}
	}
	return nil
}

func (r *reconciler) confirmEmpty(ctx context.Context, cluster string, group []*memberCheck, m *memberCheck) error {
	ctx, cancel := context.WithTimeout(ctx, 55*time.Second)
	defer cancel()
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return err
	}
	all, err := inventory(ctx, api)
	if err != nil {
		return err
	}
	if !sameGroup(cluster, all, group) {
		return unknown("etcd declarations changed before bootstrap")
	}
	t, err := m.resolve(ctx, all)
	if err != nil {
		return err
	}
	defer clear(t.config)
	if m.machineRev != t.machineRev || m.network != t.node.Revision || m.access != t.accessFrom {
		return unknown("etcd inputs changed on Machine/%s", m.Machine)
	}
	client, err := t.connect(ctx, 6*time.Second)
	if errors.Is(err, errNoConnection) {
		return unknown("cannot recheck Machine/%s before bootstrap", m.Machine)
	}
	if err != nil {
		return err
	}
	defer client.Close()
	o, err := observe(ctx, client)
	if err != nil {
		return err
	}
	defer clear(o.Active)
	defer clear(o.Persistent)
	if err := verifyBoot(o, nil); err != nil {
		return err
	}
	if o.BootID != m.boot || o.UUID != m.uuid || sha256.Sum256(o.Active) != m.config {
		return unknown("Machine/%s changed before bootstrap", m.Machine)
	}
	change, err := t.compare(ctx, o)
	clear(change)
	if err != nil {
		return err
	}
	if len(change) != 0 {
		return unknown("configuration drift on Machine/%s before bootstrap", m.Machine)
	}
	if err := t.recheck(ctx); err != nil {
		return err
	}
	if err := m.observeEtcd(ctx, t, client, o); err != nil {
		return err
	}
	if bootstrap, err := needsBootstrap(group); err != nil {
		return err
	} else if !bootstrap || m != group[0] {
		return nil
	}
	all, err = inventory(ctx, api)
	if err != nil {
		return err
	}
	if !sameGroup(cluster, all, group) {
		return unknown("etcd declarations changed before bootstrap")
	}
	err = client.Bootstrap(ctx)
	switch {
	case denied(err):
		return blocked("bootstrap etcd on Machine/%s: access denied", m.Machine)
	case errors.Is(err, fs.ErrInvalid):
		return unknown("Talos rejected bootstrap on Machine/%s, recheck membership and time synchronization", m.Machine)
	case err != nil:
		// A lost reply warrants another observation, never a retry loop.
		if r.uncertain == nil {
			r.uncertain = map[string]string{}
		}
		r.uncertain[cluster] = m.Machine
		return pending("bootstrap reply lost on Machine/" + m.Machine + ", verify etcd membership")
	}
	return pending("bootstrap requested on Machine/" + m.Machine + ", verify etcd membership")
}

func sameGroup(cluster string, all requests, group []*memberCheck) bool {
	count := 0
	for _, req := range all {
		if req.unresolved != "" {
			return false
		}
		if req.selection.Cluster == cluster && req.selection.Etcd != "" {
			if !slices.ContainsFunc(group, func(m *memberCheck) bool { return m.same(req) }) {
				return false
			}
			count++
		}
	}
	return count == len(group)
}
