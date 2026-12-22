package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/installation"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

func (live liveSession) reconcileNetwork(ctx context.Context, c instance.Config, access observe.Access, d observe.Discovery, p reconcile.Plan, opts installation.Options) (observe.Discovery, reconcile.Plan, error) {
	t := c.Tunnel
	if t == nil || t.Operator == nil {
		return d, p, nil
	}
	// Verify all other platform checks before dispatching any peer edits.
	checked := p
	checked.Changes = nil
	for _, f := range p.Changes {
		if f.Code != "wireguard" {
			checked.Changes = append(checked.Changes, f)
		}
	}
	if !controllerCandidate(c, d, checked) {
		return d, p, nil
	}
	hosts := map[string]observe.HostNetwork{}
	for name, m := range d.State.Machines {
		hosts[name] = observe.HostNetwork{Evidence: m.Tunnel}
	}
	changes, err := installation.Networks(ctx, c, access, hosts, live.profile, live.source.Verify, opts)
	if err != nil {
		return d, p, err
	}
	if opts.PlanOnly {
		for _, name := range changes.Hosts {
			before := hosts[name].Evidence
			if apis := changes.ClusterAPIs[name]; len(apis) > 0 {
				p.Change(name, "cluster-access", "Reconcile managed network and ClusterAccess ingress for "+strings.Join(apis, ", "))
			} else if before.Previous == nil && !before.AdditionalDrift {
				p.Change(name, "network", "Reconcile managed network configuration")
			}
		}
		return d, p, nil
	}
	if len(changes.Hosts) == 0 {
		return d, p, nil
	}
	targets := c.Names()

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
			return after == nil || after.Previous != nil || after.AdditionalDrift
		}) {
			break
		}
	}
	return d, p, nil
}

// Record the last verified inputs only after live platform checks and Flux
// delivery. Status is never used to authorize or skip a Talos operation.
func recordNetworkVerification(ctx context.Context, a observe.Access, desired instance.Config, keys coreapi.KeySet, name string, planOnly bool, p *reconcile.Plan) error {
	plan, err := desired.NetworkInputs().Plan(name, keys)
	if err != nil {
		return err
	}
	const ns = coreapi.DefaultWorkloads
	path := "/apis/" + distribution.APIVersion("Network") + "/namespaces/" + ns + "/networks/" + name
	b, err := a.Kubernetes(ctx, "GET", path, nil, 1<<20)
	if err != nil {
		return err
	}
	type verification struct {
		Plan       string `json:"verifiedPlan"`
		RecordedAt string `json:"verifiedPlanRecordedAt"`
	}
	type network struct {
		Metadata metav1.ObjectMeta
		Status   *verification
	}
	var live network
	if json.Unmarshal(b, &live) != nil || live.Metadata.Namespace != ns || live.Metadata.Name != name || live.Metadata.DeletionTimestamp != nil || live.Metadata.ResourceVersion == "" || !coreapi.UUID(string(live.Metadata.UID)) {
		return errors.New("cannot verify Network identity")
	}
	if live.Status != nil && live.Status.Plan == plan.Fingerprint {
		return nil
	}
	if planOnly {
		p.Change(name, "verification", "Record verified WireGuard configuration in Network status")
		return nil
	}
	// Date the record only when its inputs change. A matching legacy
	// fingerprint has no known recording time.
	record := verification{Plan: plan.Fingerprint, RecordedAt: time.Now().UTC().Format(time.RFC3339)}
	ops := []map[string]any{
		{"op": "test", "path": "/metadata/uid", "value": live.Metadata.UID},
		{"op": "test", "path": "/metadata/resourceVersion", "value": live.Metadata.ResourceVersion},
	}
	if live.Status == nil {
		ops = append(ops, map[string]any{"op": "add", "path": "/status", "value": record})
	} else {
		ops = append(ops,
			map[string]any{"op": "add", "path": "/status/verifiedPlan", "value": record.Plan},
			map[string]any{"op": "add", "path": "/status/verifiedPlanRecordedAt", "value": record.RecordedAt})
	}
	patch, err := json.Marshal(ops)
	if err != nil {
		return err
	}
	b, err = a.Kubernetes(ctx, "PATCH", path+"/status?fieldManager=chomage-bootstrap", patch, 1<<20)
	if err != nil {
		return err
	}
	var updated network
	if json.Unmarshal(b, &updated) != nil || updated.Metadata.UID != live.Metadata.UID || updated.Status == nil || *updated.Status != record {
		return errors.New("Network status write unconfirmed")
	}
	return nil
}
