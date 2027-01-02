package talosenrollment

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"slices"
	"time"

	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/talos"
)

// A role mismatch or a withdrawn API record needs a cluster decision.
// Neither is permission to drop a member or cut its network access.
type demotion struct {
	address string
	peer    request
}

func (d *demotion) Error() string { return "control plane membership requires verification" }

func retiredHost(d object, address string) bool {
	return reflect.DeepEqual(d, doc("StaticHostConfig", object{"name": address, "hostnames": []any{apiHost}}))
}

func (t *target) transition(o *talos.Observation) *demotion {
	if t.selection.Type == "worker" && o.MachineType == "controlplane" {
		return &demotion{t.node.Address, t.request}
	}
	docs, _ := parse(o.Active)
	for _, d := range docs {
		ip := text(d, "name")
		if text(d, "kind") == "StaticHostConfig" && t.ingress.kubernetes[ip+"/32"] == "worker" && retiredHost(d, ip) {
			return &demotion{ip, t.request}
		}
	}
	return nil
}

// A pass either moves the retiring member forward or cleans up one peer.
func (r *reconciler) demote(ctx context.Context, all requests, cluster string, move *demotion) error {
	controls, index, err := move.participants(ctx, cluster, all)
	if err != nil {
		return err
	}
	worker, err := all[index].resolve(ctx, all)
	if err != nil {
		return err
	}
	defer clear(worker.config)
	if worker.ingress.incomplete || worker.node.Address != move.address {
		return unknown("waiting for stable peer declarations")
	}
	probe, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	client, err := worker.connect(probe, 6*time.Second)
	if err != nil {
		return unknown("waiting for Talos on Machine/%s during role change: %v", worker.Machine, err)
	}
	defer client.Close()
	o, err := observe(probe, client)
	if err != nil {
		return err
	}
	defer clear(o.Active)
	defer clear(o.Persistent)

	if o.MachineType == "worker" {
		return r.finishDemotion(probe, all, controls, move, worker, client, o)
	}
	// Until the new boot, validate against the installed control-plane role.
	prior := slices.Clone(all)
	prior[index].Configuration = controls[0].Configuration
	prior[index].selection = controls[0].selection
	old, err := prior[index].resolve(ctx, prior)
	if err != nil {
		return err
	}
	defer clear(old.config)
	// Only our exact staged worker configuration may differ from active.
	if err := old.requireCurrent(probe, o); err != nil {
		return err
	}
	data, err := workerConfig(old, worker, o.Active)
	if err != nil {
		return err
	}
	defer clear(data)
	staged := bytes.Equal(o.Persistent, data)
	if err = verifyInstalled(o, nil, data); err != nil {
		return err
	}
	if err = client.Apply(probe, data, talos.Staged, true); err != nil {
		return blocked("Talos rejected worker configuration preview: %v", err)
	}
	m := &memberCheck{request: old.request}
	if err = m.observeEtcd(probe, old, client, o); err != nil {
		return err
	}
	if m.state.Phase == "leaving" || m.state.Leaving && m.state.Phase != "left" {
		return unknown("waiting for Machine/%s to leave etcd", worker.Machine)
	}
	left := m.state.Phase == "left" && m.state.Leaving && !m.state.Failed
	if !left && staged {
		return blocked("worker configuration staged while etcd membership is unresolved")
	}
	if !left && m.state.Leader != m.state.MemberID {
		if err = checkVoters(probe, prior, controls, m); err != nil {
			return err
		}
		msg := fmt.Sprintf("Machine/%s (%s), boot %s. Leave etcd member %x, erase its local etcd replica and reboot as worker. Verify backups and evacuate workloads first.", worker.Machine, o.UUID, o.BootID, m.state.MemberID)
		if err = approve(ctx, msg, fmt.Sprintf("DEMOTE %s %x", worker.Machine, m.state.MemberID)); err != nil {
			return err
		}
	}
	var departing *memberCheck
	if !left {
		departing = m
	}
	if err = checkVoters(probe, prior, controls, departing); err != nil {
		return err
	}
	if err = worker.confirmTransition(probe, all, client, o, m.state); err != nil {
		return err
	}
	var action string
	switch {
	case !left && m.state.Leader == m.state.MemberID:
		action = "transfer leadership"
		err = client.ForfeitLeadership(probe)
	case !left:
		action = "leave etcd"
		err = client.LeaveEtcd(probe)
	case !staged:
		action = "stage worker configuration"
		err = client.Apply(probe, data, talos.Staged, false)
	default:
		if time.Now().Before(r.rebootAfter[worker.Machine]) {
			return unknown("waiting for worker reboot on Machine/%s", worker.Machine)
		}
		action = "reboot as worker"
		err = client.Reboot(probe)
		if denied(err) || errors.Is(err, fs.ErrInvalid) {
			return blocked("Talos rejected worker reboot on Machine/%s: %v", worker.Machine, err)
		}
		// Talos starts the reboot asynchronously, even if the reply is lost.
		// Retry only after a grace period and a fresh verification above.
		if r.rebootAfter == nil {
			r.rebootAfter = map[string]time.Time{}
		}
		r.rebootAfter[worker.Machine] = time.Now().Add(90 * time.Second)
	}
	if err != nil {
		return unknown("%s on Machine/%s unconfirmed, rechecking Talos", action, worker.Machine)
	}
	return pending("verify " + action + " on Machine/" + worker.Machine)
}

func (move *demotion) participants(ctx context.Context, cluster string, all requests) (requests, int, error) {
	var controls requests
	index := -1
	for i, q := range all {
		if q.unresolved != "" || q.conflict {
			return nil, -1, blocked("ambiguous enrollment inventory")
		}
		if q.selection.Cluster != cluster {
			continue
		}
		if q.selection.Etcd != "" {
			controls = append(controls, q)
		}
		if q.selection.Type != "worker" || q.selection.Kubernetes == "" {
			continue
		}
		v, err := member(ctx, q.Network.Member)
		if err != nil {
			return nil, -1, err
		}
		if v.Address == move.address {
			index = i
		}
	}
	if index < 0 || move.address == "" || len(controls) < 2 {
		return nil, -1, blocked("require one declared worker transition and at least two remaining control planes")
	}

	if controls[0].selection.Kubernetes != all[index].selection.Kubernetes {
		return nil, -1, blocked("worker must retain its Kubernetes configuration")
	}
	return controls, index, nil
}

func (worker *target) confirmTransition(probe context.Context, all requests, client *talos.Client, o *talos.Observation, expected talos.EtcdObservation) error {
	if err := worker.recheck(probe); err != nil {
		return err
	}
	api, err := resources.ClientFromContext(probe)
	if err != nil {
		return err
	}
	now, err := inventory(probe, api)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(now, all) {
		return unknown("enrollment inventory changed during demotion")
	}
	latest, err := observe(probe, client)
	if err != nil {
		return err
	}
	defer clear(latest.Active)
	defer clear(latest.Persistent)
	if latest.BootID != o.BootID || latest.UUID != o.UUID || latest.ActiveVersion != o.ActiveVersion || !bytes.Equal(o.Active, latest.Active) || !bytes.Equal(o.Persistent, latest.Persistent) {
		return unknown("machine changed during demotion")
	}
	state, err := client.Etcd(probe)
	if err != nil || !reflect.DeepEqual(state, expected) {
		return unknown("etcd membership changed during demotion")
	}
	return nil
}

func (r *reconciler) finishDemotion(probe context.Context, all, controls requests, move *demotion, worker *target, client *talos.Client, o *talos.Observation) error {
	var err error
	if err = verifyBoot(o, nil); err != nil {
		return err
	}
	if err = worker.requireCurrent(probe, o); err != nil {
		return err
	}
	if err = client.KubernetesHealth(probe, false); err != nil {
		return unknown("waiting for worker kubelet API access: %v", err)
	}
	if err = checkVoters(probe, all, controls, nil); err != nil {
		return err
	}
	if err = worker.recheck(probe); err != nil {
		return err
	}
	if err = worker.finishNode(probe, o); err != nil {
		return err
	}
	delete(r.rebootAfter, worker.Machine)
	// Only after the new boot and verified absence from etcd may peers
	// withdraw the exact generated host record and reconcile their firewall.
	peer, err := move.peer.resolve(probe, all)
	if err != nil {
		return err
	}
	defer clear(peer.config)
	peer.retired = move.address
	if err = r.observeTarget(probe, peer, nil, &memberCheck{request: peer.request}); err != nil {
		return err
	}
	return pending("verify remaining control plane endpoints")
}

func (t *target) requireCurrent(ctx context.Context, o *talos.Observation) error {
	change, err := t.compare(ctx, o)
	defer clear(change)
	if err != nil {
		return err
	}
	if len(change) > 0 {
		return blocked("resolve configuration drift on Machine/%s before demotion", t.Machine)
	}
	return nil
}

func checkVoters(ctx context.Context, all, controls requests, leaving *memberCheck) error {
	group := make([]*memberCheck, 0, len(controls)+1)
	for _, q := range controls {
		m := &memberCheck{request: q}
		if err := m.readVoter(ctx, all); err != nil {
			return err
		}
		group = append(group, m)
	}
	if leaving != nil {
		group = append(group, leaving)
	}
	bootstrap, err := needsBootstrap(group)
	if err != nil {
		return err
	}
	if bootstrap {
		return blocked("cannot demote without an established quorum")
	}
	return nil
}

func (m *memberCheck) readVoter(ctx context.Context, all requests) error {
	t, err := m.resolve(ctx, all)
	if err != nil {
		return err
	}
	defer clear(t.config)
	c, err := t.connect(ctx, 6*time.Second)
	if err != nil {
		return unknown("cannot verify voter Machine/%s: %v", t.Machine, err)
	}
	defer c.Close()
	o, err := observe(ctx, c)
	if err != nil {
		return err
	}
	defer clear(o.Active)
	defer clear(o.Persistent)
	if err = verifyBoot(o, nil); err != nil {
		return err
	}
	docs, err := parse(o.Active)
	if err != nil {
		return err
	}
	base, err := parse(t.config)
	if err != nil {
		return err
	}
	if err = t.verifyIdentity(o, docs, base); err != nil {
		return err
	}
	if _, err = storedView(t.node, docs.find("WireguardConfig", "wg0")); err != nil {
		return err
	}
	if err = checkLink(o, t.node, true); err != nil {
		return err
	}
	if err = c.KubernetesHealth(ctx, true); err != nil {
		return unknown("waiting for control plane Machine/%s: %v", m.Machine, err)
	}
	return m.observeEtcd(ctx, t, c, o)
}

// Replace only documents owned by the control-plane renderer. Start from
// installed bytes so that disk, pool, link and unrelated documents survive.
func workerConfig(old, worker *target, active []byte) ([]byte, error) {
	docs, err := parse(active)
	if err != nil {
		return nil, err
	}
	before, err := parse(old.config)
	if err != nil {
		return nil, err
	}
	after, err := parse(worker.config)
	if err != nil {
		return nil, err
	}
	root := docs.find("", "")
	machine := child(root, "machine")
	desired := child(after.find("", ""), "machine")
	if text(machine, "type") != "controlplane" || text(desired, "type") != "worker" ||
		text(child(machine, "ca"), "crt") != text(child(desired, "ca"), "crt") || text(machine, "token") != text(desired, "token") ||
		!reflect.DeepEqual(before.find("DiscoveryIdentityConfig", ""), after.find("DiscoveryIdentityConfig", "")) ||
		!reflect.DeepEqual(child(before.find("", ""), "cluster"), child(after.find("", ""), "cluster")) {
		return nil, blocked("worker must retain the installed cluster identity")
	}
	machine["type"], machine["ca"] = desired["type"], desired["ca"]
	kept := make(documents, 0, len(docs))
	for _, d := range docs {
		kind, name := text(d, "kind"), text(d, "name")
		source, dest := before.find(kind, name), after.find(kind, name)
		if kind == "" || source == nil || reflect.DeepEqual(source, dest) {
			kept = append(kept, d)
			continue
		}
		if !reflect.DeepEqual(d, source) {
			return nil, blocked("cannot replace customized %s during demotion", kind)
		}
		if dest != nil {
			kept = append(kept, dest)
		}
	}
	for _, d := range after {
		if kept.find(text(d, "kind"), text(d, "name")) == nil {
			kept = append(kept, d)
		}
	}
	kept, _, err = reconcileDiscovery(kept, after)
	if err != nil {
		return nil, err
	}
	kept, _, err = worker.ingress.reconcile(kept, after, worker.node)
	if err != nil {
		return nil, err
	}
	return kept.build()
}
