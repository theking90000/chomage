package main

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/installation"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

func reconcileExternal(ctx context.Context, c intent.Config, source installation.Source, access observe.Access, d observe.Discovery, p reconcile.Plan, planOnly bool, step func(string)) (observe.Discovery, reconcile.Plan, error) {
	t := c.Tunnel
	if t == nil || t.Operator == nil {
		return d, p, nil
	}
	hub := d.State.Machines[t.Hub].Tunnel
	if hub == nil || maps.Equal(hub.External, t.External) {
		return d, p, nil
	}
	// All other platform checks must pass against the actual peer set.
	prior, actual := c, *t
	actual.External = hub.External
	prior.Tunnel = &actual
	checked := compare(prior, d)
	if prior.Validate() != nil || !controllerCandidate(prior, d, checked) {
		return d, p, nil
	}
	const action = "Reconcile external WireGuard peers and their host routes"
	if planOnly {
		checked.Change(t.Hub, "wireguard", action)
		return d, checked, nil
	}
	step(action)
	if err := source.Verify(ctx); err != nil {
		return d, p, err
	}
	err := editControlPlane(ctx, c, access, func(raw []byte) ([]byte, error) { return talosconfig.WithExternalPeers(raw, c, hub.External) })
	if err != nil {
		return d, p, err
	}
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
		if after := d.State.Machines[t.Hub].Tunnel; after != nil && maps.Equal(after.External, t.External) {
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
