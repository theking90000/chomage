package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/installation"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

func reconcileNetwork(ctx context.Context, c intent.Config, source installation.Source, access observe.Access, d observe.Discovery, p reconcile.Plan, planOnly bool, step func(string)) (observe.Discovery, reconcile.Plan, error) {
	t := c.Tunnel
	if t == nil || t.Operator == nil {
		return d, p, nil
	}
	// Verify all other platform checks before dispatching any peer edits.
	checked := p
	checked.Changes = nil
	var targets []string
	for _, f := range p.Changes {
		if f.Code == "wireguard" {
			targets = append(targets, f.Target)
		} else {
			checked.Changes = append(checked.Changes, f)
		}
	}
	if len(targets) == 0 || planOnly || !controllerCandidate(c, d, checked) {
		return d, p, nil
	}
	// Keep the control plane's private proxy reachable while editing workers.
	if i := slices.Index(targets, t.Hub); i >= 0 {
		targets[i], targets[len(targets)-1] = targets[len(targets)-1], targets[i]
	}
	for _, name := range targets {
		step("Reconciling WireGuard peers on " + name)
		if err := source.Verify(ctx); err != nil {
			return d, p, err
		}
		before := d.State.Machines[name].Tunnel.Previous
		err := editMachine(ctx, c, access, name, func(raw []byte) ([]byte, error) { return talosconfig.WithWireGuard(raw, c, name, *before) })
		if err != nil {
			return d, p, err
		}
	}
	var err error
	wait, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for {
		select {
		case <-wait.Done():
			return d, p, errors.New("WireGuard peer update unconfirmed, rerun chomage to inspect live peers")
		case <-time.After(time.Second):
		}
		d, err = access.Live(wait, c)
		if err != nil {
			return d, p, err
		}
		p = compare(c, d)
		if !slices.ContainsFunc(targets, func(name string) bool {
			after := d.State.Machines[name].Tunnel
			return after == nil || after.Previous != nil
		}) {
			break
		}
	}
	return d, p, nil
}

// Record the last verified inputs only after live platform checks and Flux
// delivery. Status is never used to authorize or skip a Talos operation.
func recordNetworkVerification(ctx context.Context, a observe.Access, desired intent.Config, keys intent.KeySet, name string, planOnly bool, p *reconcile.Plan) error {
	plan, err := desired.PlanNetwork(name, keys)
	if err != nil {
		return err
	}
	ns := desired.GitOps.WorkloadNamespace
	path := "/apis/" + intent.LocalAPIVersion + "/namespaces/" + ns + "/networks/" + name
	b, err := a.Kubernetes(ctx, "GET", path, nil, 1<<20)
	if err != nil {
		return err
	}
	type network struct {
		Metadata metav1.ObjectMeta
		Status   *struct{ VerifiedPlan string }
	}
	var live network
	if json.Unmarshal(b, &live) != nil || live.Metadata.Namespace != ns || live.Metadata.Name != name || live.Metadata.DeletionTimestamp != nil || live.Metadata.ResourceVersion == "" || !intent.UUID(string(live.Metadata.UID)) {
		return errors.New("cannot verify Network identity")
	}
	if live.Status != nil && live.Status.VerifiedPlan == plan.Fingerprint {
		return nil
	}
	if planOnly {
		p.Change(name, "verification", "Record verified WireGuard configuration in Network status")
		return nil
	}
	add := map[string]any{"op": "add", "path": "/status/verifiedPlan", "value": plan.Fingerprint}
	if live.Status == nil {
		add["path"], add["value"] = "/status", map[string]string{"verifiedPlan": plan.Fingerprint}
	}
	patch, err := json.Marshal([]map[string]any{
		{"op": "test", "path": "/metadata/uid", "value": live.Metadata.UID},
		{"op": "test", "path": "/metadata/resourceVersion", "value": live.Metadata.ResourceVersion},
		add,
	})
	if err != nil {
		return err
	}
	b, err = a.Kubernetes(ctx, "PATCH", path+"/status?fieldManager=chomage-bootstrap", patch, 1<<20)
	if err != nil {
		return err
	}
	var updated network
	if json.Unmarshal(b, &updated) != nil || updated.Metadata.UID != live.Metadata.UID || updated.Status == nil || updated.Status.VerifiedPlan != plan.Fingerprint {
		return errors.New("Network status write unconfirmed")
	}
	return nil
}
