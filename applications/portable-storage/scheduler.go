package main

import (
	"context"
	"fmt"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic"
	fw "k8s.io/kube-scheduler/framework"
	"log"
	"slices"
	"time"
)

const pluginName = "PortableStorage"

type plugin struct{ store }

func newPlugin(_ context.Context, _ runtime.Object, h fw.Handle) (fw.Plugin, error) {
	c, err := dynamic.NewForConfig(h.KubeConfig())
	return &plugin{store{c}}, err
}
func (*plugin) Name() string                                { return pluginName }
func (*plugin) PreFilterExtensions() fw.PreFilterExtensions { return nil }
func (*plugin) ScoreExtensions() fw.ScoreExtensions         { return nil }
func (*plugin) EventsToRegister(context.Context) ([]fw.ClusterEventWithHint, error) {
	var events []fw.ClusterEventWithHint
	for _, r := range []fw.EventResource{fw.Node, fw.PersistentVolumeClaim, fw.PersistentVolume, fw.StorageClass, "portablevolumes.v1.storage.chomage.dev", "storagepools.v1.storage.chomage.dev", "backuprepositories.v1.backup.chomage.dev"} {
		events = append(events, fw.ClusterEventWithHint{Event: fw.ClusterEvent{Resource: r, ActionType: fw.All}})
	}
	return events, nil
}

type plan struct {
	requests []*volume
	pools    []object
	now      int64
	budget   *budget
}

func (p *plan) Clone() fw.StateData   { return p } // immutable after PreFilter
func readPlan(cs fw.CycleState) *plan { d, _ := cs.Read(pluginName); p, _ := d.(*plan); return p }
func (s *plugin) PreFilter(ctx context.Context, cs fw.CycleState, pod *core.Pod, _ []fw.NodeInfo) (*fw.PreFilterResult, *fw.Status) {
	p := &plan{now: time.Now().Unix()}
	seen := map[string]bool{}
	for _, m := range pod.Spec.Volumes {
		name := ""
		if m.PersistentVolumeClaim != nil {
			name = m.PersistentVolumeClaim.ClaimName
		} else if m.Ephemeral != nil {
			name = pod.Name + "-" + m.Name
		}
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		v, err := s.claim(ctx, pod.Namespace, name)
		if err != nil {
			return nil, fw.AsStatus(err)
		}
		if v != nil {
			p.requests = append(p.requests, v)
		}
	}
	if len(p.requests) > 0 {
		list, err := s.client.Resource(pools).List(ctx, meta.ListOptions{})
		if err != nil {
			return nil, fw.AsStatus(err)
		}
		p.pools = list.Items
		p.budget, err = s.inventory(ctx, p.now)
		if err != nil {
			return nil, fw.AsStatus(err)
		}
	}
	cs.Write(pluginName, p)
	return nil, nil
}
func (x state) allows(node string) bool {
	if x.Lost != 0 || x.LastNode != "" || len(x.Blockers) > 0 {
		return false
	}
	switch x.Phase {
	case "Detached":
		// Bound growth without ever discarding a quarantined generation.
		return len(x.Cache)+len(x.Quarantine) < 128 && x.Receipt == nil
	case "Reserved", "Attaching", "Attached", "Idle":
		return x.Placement.Node == node
	}
	return false
}

// Simulate this Pod's combined demand on a private copy. Pool resourceVersion
// checks in Reserve arbitrate races with other scheduling cycles.
func (p *plan) choose(node string) ([]copyInfo, int64, error) {
	var chosen []copyInfo
	var score int64
	if p == nil || len(p.requests) == 0 {
		return nil, 0, nil
	}
	candidates := make([]*object, len(p.pools))
	for i := range p.pools {
		if str(&p.pools[i], "spec", "machine") == node {
			candidates[i] = p.pools[i].DeepCopy()
		}
	}
	for _, v := range p.requests {
		x := v.State
		if v.DeletionTimestamp != nil || !x.allows(node) {
			return nil, 0, fmt.Errorf("%s placement is %s on %s", v.Name, x.Phase, x.Placement.Node)
		}
		var best *object
		rank := -1
		for _, pool := range candidates {
			if pool == nil || !eligibleAt(pool, v, node, p.now) {
				continue
			}
			if x.Phase != "Detached" && x.Placement.UID != string(pool.GetUID()) {
				continue
			}
			target := copyInfo{Node: node, UID: string(pool.GetUID())}
			if x.Phase == "Detached" && (p.budget == nil || !p.budget.fits(node, target.UID, p.requests, append(chosen, target), p.now)) {
				continue
			}
			r := 0
			for _, c := range x.Cache {
				if c.UID == string(pool.GetUID()) && reusable(x, c, p.now) {
					r = 100
				}
			}
			if r > rank {
				rank = r
				best = pool
			}
		}
		if best == nil {
			return nil, 0, fmt.Errorf("no eligible capacity for %s", v.Name)
		}
		a := best.GetAnnotations()
		if a == nil {
			a = map[string]string{}
		}
		a[bytesPrefix+v.Name] = fmt.Sprint(reservedBytes(v, string(best.GetUID()), p.now))
		best.SetAnnotations(a)
		chosen = append(chosen, copyInfo{Node: node, Pool: best.GetName(), UID: string(best.GetUID()), Epoch: x.Placement.Epoch + 1})
		score += int64(rank)
	}
	return chosen, score / int64(len(chosen)), nil
}
func (*plugin) Filter(_ context.Context, cs fw.CycleState, _ *core.Pod, n fw.NodeInfo) *fw.Status {
	if p := readPlan(cs); p != nil && len(p.requests) > 0 && n.Node().Labels[driver+"/enabled"] != "true" {
		return fw.NewStatus(fw.UnschedulableAndUnresolvable, "portable CSI node is not registered")
	}
	if _, _, err := readPlan(cs).choose(n.Node().Name); err != nil {
		return fw.NewStatus(fw.UnschedulableAndUnresolvable, err.Error())
	}
	return nil
}
func (*plugin) Score(_ context.Context, cs fw.CycleState, _ *core.Pod, n fw.NodeInfo) (int64, *fw.Status) {
	_, score, err := readPlan(cs).choose(n.Node().Name)
	return score, fw.AsStatus(err)
}
func (s *plugin) Reserve(ctx context.Context, cs fw.CycleState, pod *core.Pod, node string) *fw.Status {
	p := readPlan(cs)
	if p == nil {
		return fw.AsStatus(fmt.Errorf("missing scheduling plan"))
	}
	targets, _, err := p.choose(node)
	if err != nil {
		return fw.AsStatus(err)
	}
	var check []string
	for i, old := range p.requests {
		v := *old
		x := &v.State
		x.Conditions = slices.Clone(x.Conditions)
		if x.Phase == "Detached" {

			x.Phase = "Reserved"
			x.Placement = targets[i]
		}
		if x.Phase == "Reserved" {
			check = append(check, x.Placement.UID)
		}
		x.Reservations = cloneReservations(x.Reservations)
		x.Reservations[string(pod.UID)] = reservation{pod.Name, time.Now().Unix() + 600}
		if err = s.save(ctx, &v); err != nil {
			return fw.AsStatus(err)
		}
		if err = s.hold(ctx, &v); err != nil {
			return fw.AsStatus(err)
		}
	}
	return fw.AsStatus(s.checkCapacity(ctx, node, check))
}
func cloneReservations(in map[string]reservation) map[string]reservation {
	out := map[string]reservation{}
	for k, r := range in {
		out[k] = r
	}
	return out
}
func (s *plugin) Unreserve(ctx context.Context, cs fw.CycleState, pod *core.Pod, node string) {
	p := readPlan(cs)
	if p == nil {
		return
	}
	for _, old := range p.requests {
		v, err := s.load(ctx, old.Name)
		if err != nil || v.State.Placement.Node != node {
			continue
		}
		if _, ok := v.State.Reservations[string(pod.UID)]; !ok {
			continue
		}
		delete(v.State.Reservations, string(pod.UID))
		if err = s.save(ctx, v); err != nil {
			log.Printf("reservation cleanup %s: %v", v.Name, err)
		}
	}
}
func (*plugin) PreBindPreFlight(context.Context, fw.CycleState, *core.Pod, string) (*fw.PreBindPreFlightResult, *fw.Status) {
	return nil, nil
}
func (s *plugin) PreBind(ctx context.Context, cs fw.CycleState, pod *core.Pod, node string) *fw.Status {
	p := readPlan(cs)
	if p == nil {
		return fw.AsStatus(fmt.Errorf("missing scheduling plan"))
	}
	var check []string
	for _, old := range p.requests {
		v, err := s.claim(ctx, pod.Namespace, old.Spec.Claim)
		if err != nil {
			return fw.AsStatus(err)
		}
		if v == nil || v.Name != old.Name || !v.State.allows(node) || v.State.Placement.Node != node || v.State.Reservations[string(pod.UID)].Expires <= time.Now().Unix() {
			return fw.AsStatus(fmt.Errorf("lost reservation for %s", old.Name))
		}
		if v.State.Phase == "Reserved" {
			check = append(check, v.State.Placement.UID)
		}
		if err = s.hold(ctx, v); err != nil {
			return fw.AsStatus(err)
		}
	}
	return fw.AsStatus(s.checkCapacity(ctx, node, check))
}
