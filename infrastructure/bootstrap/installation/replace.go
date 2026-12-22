package installation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"time"

	machineapi "github.com/siderolabs/talos/pkg/machinery/api/machine"
	talos "github.com/siderolabs/talos/pkg/machinery/client"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/internal/review"
	"github.com/theking90000/chomage/infrastructure/internal/clients"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

type replacement struct {
	live   observe.Membership
	node   observe.FailedNode
	health observe.Health
	access observe.Access
}

// A two-voter observation is valid only for resuming after removal. Both
// survivors must agree on membership and remain healthy in either case.
func (r replacement) survivors(c instance.Config, name string) error {
	h := r.health
	if len(c.ControlPlanes()) != 3 || name == c.Tunnel.Hub || c.Machines[name].Role != "controlplane" ||
		!coreapi.UUID(r.live.UID) || !h.Quorum() || h.Leader == 0 || h.Reachable[name] || h.Healthy[name] {
		return errors.New("replacement requires a fenced, unavailable control plane and two healthy voters with a leader")
	}
	count := 2
	if h.Voters[name] != 0 {
		count++
	}
	if len(h.Voters) != count {
		return errors.New("unexpected etcd roster, inspect member IDs and private peer URLs")
	}
	leader := false
	for _, id := range c.ControlPlanes() {
		if id == name {
			continue
		}
		if !h.Healthy[id] || h.Voters[id] == 0 || !coreapi.UUID(h.UUIDs[id]) || h.UUIDs[id] != r.live.Nodes[id] {
			return fmt.Errorf("verify surviving voter %s against its Talos and Kubernetes identities", id)
		}
		leader = leader || h.Voters[id] == h.Leader
	}
	if !leader {
		return errors.New("wait for a surviving control plane to become leader")
	}
	return nil
}

func (r replacement) safe(c instance.Config, name string) error {
	if !coreapi.UUID(r.node.UID) || r.node.Revision == "" || !coreapi.UUID(r.node.UUID) || r.node.UUID != r.live.Nodes[name] {
		return errors.New("missing failed Node identity, verify membership and use ordinary enrollment after confirmed removal")
	}
	return r.survivors(c, name)
}

func inspectReplacement(ctx context.Context, c instance.Config, pair *observe.Profiles, name string) (replacement, error) {
	var r replacement
	var err error
	r.live, r.node, r.access, err = observe.ReplacementInventory(ctx, c, pair, name)
	if err != nil {
		return r, err
	}
	r.health, err = observe.ControlPlaneHealth(ctx, c, pair)
	return r, err
}

func (i *installer) replacementEvidence(ctx context.Context, c instance.Config, name string) (replacement, error) {
	r, err := i.ops.replacement(ctx, c, i.pair, name)
	if err != nil {
		return r, err
	}
	return r, r.safe(c, name)
}

func (r replacement) sameTarget(other replacement) bool {
	return r.live.UID == other.live.UID && r.live.ServiceAccountIssuer == other.live.ServiceAccountIssuer &&
		maps.Equal(r.live.Nodes, other.live.Nodes) && r.node.UID == other.node.UID && r.node.Host == other.node.Host &&
		r.node.UUID == other.node.UUID
}

func removeVoter(ctx context.Context, c instance.Config, a observe.Access, id uint64) error {
	raw, cluster, err := a.TalosClient()
	defer clear(raw)
	if err != nil {
		return err
	}
	ip := c.NodeAddress(c.Tunnel.Hub)
	api, err := clients.NewTalos(ctx, raw, cluster, ip)
	if err != nil {
		return err
	}
	defer api.Close()
	wait, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := api.EtcdRemoveMemberByID(talos.WithNode(wait, ip), &machineapi.EtcdRemoveMemberByIDRequest{MemberId: id}); err != nil {
		return clients.ErrTalos
	}
	return nil
}

// No automatic retries of either destructive operation. On interruption,
// identify the remaining step from the live roster and Node UID.
func (i *installer) replaceControlPlane(ctx context.Context, name string) error {
	c := i.desired
	if len(c.ControlPlanes()) != 3 || c.Machines[name].Role != "controlplane" || name == c.Tunnel.Hub {
		return errors.New("select an unavailable member of a three-control-plane cluster")
	}
	r, err := i.replacementEvidence(ctx, c, name)
	if err != nil {
		return err
	}
	if err := i.requireProvisioning(name); err != nil {
		return err
	}
	if i.opts.PlanOnly {
		return Need{"Verify a fresh Debian host and confirm permanent fencing before replacing " + name}
	}
	next, err := i.discoverDebian(ctx, name)
	if err != nil {
		return err
	}
	for _, uuid := range r.live.Nodes {
		if next.Identity.UUID == uuid {
			return errors.New("replacement hardware must differ from every registered machine")
		}
	}
	oldID := r.health.Voters[name]
	action := "Finish removing the stale Kubernetes Node"
	if oldID != 0 {
		action = fmt.Sprintf("Remove etcd voter %016x and its Kubernetes Node", oldID)
	}
	prompt := fmt.Sprintf("%s in cluster %s (%s) for %s, old hardware %s, replacement hardware %s. Confirm the old host is permanently fenced, its keys remain trusted, backups are verified and the two survivors may continue alone?", action, c.Cluster.Name, r.live.UID, name, r.node.UUID, next.Identity.UUID)
	if err := i.ui.Interactive(func(t review.Terminal) error { return review.Ask(ctx, t.Out, t.Line, prompt) }); err != nil {
		return err
	}

	c.Cluster.Trust.SystemUID = r.live.UID
	check, err := i.replacementEvidence(ctx, c, name)
	if err != nil {
		return err
	}
	if !r.sameTarget(check) || !maps.Equal(r.health.Voters, check.health.Voters) {
		return errors.New("replacement evidence changed during review, inspect membership again")
	}
	if oldID != 0 {
		if err := i.verify(ctx); err != nil {
			return err
		}
		writeErr := i.ops.removeVoter(ctx, c, check.access, oldID)
		after, readErr := i.replacementEvidence(ctx, c, name)
		want := maps.Clone(check.health.Voters)
		delete(want, name)
		if readErr != nil || !check.sameTarget(after) || !maps.Equal(want, after.health.Voters) {
			return errors.Join(errors.New("etcd removal unconfirmed, check the exact two remaining voters before resuming replacement"), readErr, writeErr)
		}
		check = after
	}
	if err := i.verify(ctx); err != nil {
		return err
	}
	uid := types.UID(check.node.UID)
	body, err := json.Marshal(metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &check.node.Revision}})
	if err != nil {
		return err
	}
	writeErr := i.ops.deleteNode(ctx, check.access, check.node.Host, body)
	after, readErr := i.ops.replacement(ctx, c, i.pair, name)
	if readErr == nil {
		readErr = after.survivors(c, name)
	}
	want := maps.Clone(check.live.Nodes)
	delete(want, name)
	if readErr != nil || after.live.UID != r.live.UID || after.live.ServiceAccountIssuer != r.live.ServiceAccountIssuer ||
		!maps.Equal(check.health.Voters, after.health.Voters) || !maps.Equal(want, after.live.Nodes) {
		return errors.Join(errors.New("Node retirement unconfirmed, inspect the registration before resuming"), readErr, writeErr)
	}
	// The ordinary join path rechecks both voters, the pre-staged peer,
	// Debian and disk approval. Keep the approved replacement pinned.
	i.desired.Cluster.Trust.SystemUID = r.live.UID
	i.replacementTarget = next
	return nil
}
