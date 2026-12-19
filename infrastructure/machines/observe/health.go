package observe

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	machine "github.com/siderolabs/talos/pkg/machinery/api/machine"
	"github.com/siderolabs/talos/pkg/machinery/client"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/internal/clients"
)

// Health is one authenticated observation, indexed by Machine name. A missing
// entry never proves a machine is gone or authorizes a membership change.
type Health struct {
	Voters               map[string]uint64
	UUIDs                map[string]string
	Healthy, Reachable   map[string]bool
	Leader               uint64
	leaderless, declared int
}

func (h Health) Quorum() bool {
	healthy, leader := 0, false
	for name, id := range h.Voters {
		if h.Healthy[name] && id != 0 {
			healthy++
			leader = leader || h.Leader == id
		}
	}
	return leader && healthy > len(h.Voters)/2
}

func (h Health) String() string {
	if h.Leader == 0 && h.declared > 0 && h.leaderless > h.declared/2 {
		return fmt.Sprintf("confirmed quorum loss, %d control planes repeatedly report no etcd leader. Restore the original voters before changing membership", h.leaderless)
	}
	if !h.Quorum() {
		return "insufficient evidence for quorum, verify private Talos access, the voting roster and a common etcd leader before changing membership"
	}
	var missing []string
	for name := range h.Voters {
		if !h.Healthy[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return fmt.Sprintf("degraded, %d of %d etcd voters healthy, quorum remains. Check %s for recovery before considering replacement", len(h.Voters)-len(missing), len(h.Voters), strings.Join(missing, ", "))
	}
	return fmt.Sprintf("%d healthy etcd voters, quorum verified", len(h.Voters))
}

type voterReport struct {
	uuid                string
	local, leader, term uint64
	voters              map[string]uint64
	leaderless          bool
	err                 error
}

// Read each authenticated private endpoint directly. An unreachable proxy
// must not obscure the observations available from the other control planes.
func ControlPlaneHealth(ctx context.Context, c intent.Config, dir string) (Health, error) {
	r, err := inventoryReader(c, dir)
	if err != nil {
		return Health{}, err
	}
	planes := c.ControlPlanes()
	reports := make([]voterReport, len(planes))
	var group sync.WaitGroup
	for i, name := range planes {
		if !c.Tunnel.RecoveryEndpoint(name) {
			reports[i].err = errors.New("no declared recovery endpoint")
			continue
		}
		group.Go(func() {
			report, err := voterHealth(ctx, r.Access, c, name)
			report.err = err
			reports[i] = report
		})
	}
	group.Wait()
	if err := ctx.Err(); err != nil {
		return Health{}, err
	}
	return combineVoters(planes, reports)
}

func combineVoters(names []string, reports []voterReport) (Health, error) {
	h := Health{UUIDs: map[string]string{}, Healthy: map[string]bool{}, Reachable: map[string]bool{}, declared: len(names)}
	var term uint64
	seenIDs, seenUUIDs := map[uint64]bool{}, map[string]bool{}
	for i, name := range names {
		v := reports[i]
		if v.err != nil {
			return Health{}, fmt.Errorf("%s, %w", name, v.err)
		}
		if v.uuid == "" {
			continue
		}
		if seenUUIDs[v.uuid] || v.local != 0 && seenIDs[v.local] {
			return Health{}, fmt.Errorf("%s, duplicate hardware or etcd member identity", name)
		}
		seenUUIDs[v.uuid], seenIDs[v.local] = true, true
		h.Reachable[name], h.UUIDs[name] = true, v.uuid
		if v.leaderless {
			h.leaderless++
		}
		if v.voters == nil {
			continue
		}
		leader := false
		for _, id := range v.voters {
			leader = leader || id == v.leader
		}
		if v.local == 0 || v.voters[name] != v.local || v.term == 0 || v.leader == 0 || !leader ||
			h.Voters != nil && (!maps.Equal(h.Voters, v.voters) || h.Leader != v.leader || term != v.term) {
			return Health{}, errors.New("etcd identities, voting membership, leader or Raft term disagree")
		}
		h.Voters, h.Leader, term = v.voters, v.leader, v.term
		h.Healthy[name] = true
	}
	for i, name := range names {
		if h.leaderless > h.declared/2 && reports[i].leader != 0 {
			return Health{}, errors.New("conflicting reports of a live etcd leader")
		}
		if local := reports[i].local; h.Voters != nil && local != 0 && h.Voters[name] != local {
			return Health{}, fmt.Errorf("%s, local etcd ID differs from voting membership", name)
		}
	}
	return h, nil
}

func voterHealth(ctx context.Context, a Access, c intent.Config, name string) (voterReport, error) {
	var v voterReport
	ip := c.ClientAddress(name)
	r := a.reader()
	defer r.close()
	r.talosHub = ip
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	m, err := inspectMachine(ctx, &memberReader{reader: r}, c, name)
	if errors.Is(err, ErrTalosUnavailable) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	v.uuid = m.Identity.UUID
	if !checkListeners(ctx, r, ip, ip, m.Hostname) {
		return v, errors.New("cannot verify private etcd listeners")
	}
	t, err := r.talosEndpoint(ctx, ip)
	if err != nil {
		return v, err
	}
	// Talos queries local etcd status without requiring a leader. Membership
	// reads require a leader, so missing lists alone cannot prove quorum loss.
	local := client.WithNode(ctx, ip)
	for attempt := 0; attempt < 2; attempt++ {
		resp, err := t.EtcdStatus(local)
		if err != nil {
			return v, nil
		}
		if len(resp.Messages) != 1 || !clients.ValidNode(resp.Messages[0].GetMetadata(), ip) {
			return v, errShape
		}
		st := resp.Messages[0].GetMemberStatus()
		if st == nil || st.MemberId == 0 || st.IsLearner || st.RaftTerm == 0 || v.local != 0 && v.local != st.MemberId {
			return v, errors.New("invalid or changing local etcd voter identity")
		}
		v.local, v.leader, v.term = st.MemberId, st.Leader, st.RaftTerm
		if st.Leader == 0 {
			if attempt == 1 {
				v.leaderless = true
				return v, nil
			}
			select {
			case <-ctx.Done():
				return v, nil
			case <-time.After(3 * time.Second):
				continue
			}
		}
		if len(st.Errors) != 0 || st.RaftAppliedIndex == 0 || st.RaftAppliedIndex > st.RaftIndex {
			return v, nil
		}
		break
	}
	id, err := localEtcdID(ctx, r, ip)
	if err != nil || id != v.local {
		return v, errors.New("cannot corroborate the local etcd member ID")
	}
	services, err := get[service](ctx, r, ip, "services")
	if err != nil || !slices.ContainsFunc(services, func(s resource[service]) bool {
		return s.Metadata.ID == "etcd" && s.Spec.Running && s.Spec.Healthy && !s.Spec.Unknown
	}) {
		return v, nil
	}
	list, err := t.EtcdMemberList(local, &machine.EtcdMemberListRequest{QueryLocal: true})
	if err != nil {
		return v, nil
	}
	if len(list.Messages) != 1 || !clients.ValidNode(list.Messages[0].GetMetadata(), ip) {
		return v, errShape
	}
	v.voters, err = declaredVoters(c, list.Messages[0].GetMembers())
	return v, err
}

// Compare the observed set, including a possible post-removal subset, to
// declared hosts. The caller must verify the exact authorized transition.
func declaredVoters(c intent.Config, members []*machine.EtcdMember) (map[string]uint64, error) {
	names := map[string]string{}
	for _, name := range c.ControlPlanes() {
		host := c.Machines[name].Hostname
		if host == "" {
			host = name
		}
		if names[host] != "" {
			return nil, errMembers
		}
		names[host] = name
	}
	expected := map[string]string{}
	for _, m := range members {
		name := names[m.GetHostname()]
		if name == "" || c.NodeAddress(name) == "" {
			return nil, errMembers
		}
		expected[m.Hostname] = c.NodeAddress(name)
	}
	ids, err := validateVoters(members, expected, "")
	if err != nil {
		return nil, err
	}
	out := map[string]uint64{}
	for host, id := range ids {
		out[names[host]] = id
	}
	return out, nil
}
