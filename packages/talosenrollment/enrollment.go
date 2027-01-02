// Package talosenrollment reconciles Talos installations and their clusters.
package talosenrollment

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/resources"
)

//go:embed crds/*.yaml
var definitions embed.FS

// Resources maintains only the TalosEnrollment CRD, without contacting hosts.
func Resources() base.Reconciler { return resources.Definitions(definitions) }

// New maintains the enrollment definition and checks each declared target once per pass.
func New() base.Reconciler {
	return compose.Sequential{Resources(), &reconciler{boots: make(map[string]*attempt)}}
}

// A boot is remembered only to verify an approved handoff or prevent a replay.
// No pass inherits permission to start a new handoff.
type reconciler struct {
	boots       map[string]*attempt
	uncertain   map[string]string
	rebootAfter map[string]time.Time
}

func (r *reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return base.Result{}, err
	}
	all, err := inventory(ctx, api)
	if err != nil {
		return result(ctx, "list TalosEnrollment", err)
	}
	var results []base.Result
	var failures []error
	groups := map[string][]*memberCheck{}
	transitions := map[string]*demotion{}
	for i := range all {
		if ctx.Err() != nil {
			return base.Result{}, ctx.Err()
		}
		req := &all[i]
		check := &memberCheck{request: *req}
		if req.selection.Etcd != "" {
			cluster := req.selection.Cluster
			groups[cluster] = append(groups[cluster], check)
		}
		slog.DebugContext(ctx, "Talos enrollment started", "machine", req.Machine)
		start := time.Now()
		err := r.reconcile(ctx, check, all)
		slog.DebugContext(ctx, "Talos enrollment finished", "machine", req.Machine, "duration", time.Since(start))
		if move, ok := err.(*demotion); ok {
			cluster := req.selection.Cluster
			if prior := transitions[cluster]; prior != nil && prior.address != move.address {
				move.address = "" // ambiguous withdrawal
			}
			if _, exists := groups[cluster]; !exists {
				groups[cluster] = nil
			}
			transitions[cluster] = move
			continue
		}
		got, err := result(ctx, "TalosEnrollment/"+req.name, err)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		results = append(results, got)
	}
	for _, cluster := range slices.Sorted(maps.Keys(groups)) {
		var err error
		if move := transitions[cluster]; move != nil {
			err = r.demote(ctx, all, cluster, move)
		} else {
			err = r.reconcileEtcd(ctx, cluster, groups[cluster])
		}
		got, err := result(ctx, "Cluster/"+cluster, err)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		results = append(results, got)
	}
	for name, boot := range r.boots {
		if !all.contains(name) || boot.expired() {
			delete(r.boots, name)
		}
	}
	return compose.Merge(results...), errors.Join(append(failures, ctx.Err())...)
}

func (r *reconciler) reconcile(ctx context.Context, req *memberCheck, all requests) error {
	t, err := req.resolve(ctx, all)
	if err != nil {
		return err
	}
	defer clear(t.config)
	boot := r.boots[req.name]
	if boot != nil && !boot.matches(t) {
		return blocked("the enrollment changed during a boot, verify the host before continuing")
	}
	err = r.observeTarget(ctx, t, boot, req)
	if err == nil {
		delete(r.boots, req.name)
		return nil
	}
	// A TLS error, denied read or any reply over the permanent route stops
	// provisioning. A timeout alone cannot justify a disk operation.
	if !errors.Is(err, errNoConnection) || ctx.Err() != nil {
		return err
	}
	if !r.rebootAfter[req.Machine].IsZero() {
		return unknown("waiting for worker reboot on Machine/%s", req.Machine)
	}
	if boot != nil {
		return unknown("approved handoff dispatched, waiting for Talos on the declared management network")
	}
	if t.provisioning == nil {
		return unknown("cannot reach Talos on Machine/%s through NetworkMember/%s", req.Machine, t.accessFrom)
	}
	relay, err := t.relayForBoot(ctx, all)
	if err != nil {
		return err
	}
	if relay != nil {
		defer clear(relay.config)
		if err = relay.checkRelay(ctx, r.boots[relay.name]); err != nil {
			return err
		}
	}
	return r.provision(ctx, t, relay)
}

type condition base.Result

func (c condition) Error() string { return c.Message }
func blocked(format string, args ...any) error {
	return condition{State: base.Blocked, Message: fmt.Sprintf(format, args...)}
}
func unknown(format string, args ...any) error {
	return condition{State: base.Unknown, Message: fmt.Sprintf(format, args...)}
}
func pending(message string) error { return condition{State: base.Pending, Message: message} }

func result(ctx context.Context, name string, err error) (base.Result, error) {
	if ctx.Err() != nil {
		return base.Result{}, ctx.Err()
	}
	if err == nil {
		return base.Result{State: base.Converged}, nil
	}
	var c condition
	if !errors.As(err, &c) {
		return base.Result{}, fmt.Errorf("%s: %w", name, err)
	}
	return base.Result{State: c.State, Message: name + ": " + c.Message}, nil
}
