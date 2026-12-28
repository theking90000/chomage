// Package talosenrollment reconciles standalone Talos installations.
package talosenrollment

import (
	"context"
	"embed"
	"errors"
	"fmt"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/resources"
)

//go:embed crds/*.yaml
var definitions embed.FS

// New maintains the enrollment definition and checks each declared target once per pass.
func New() base.Reconciler {
	return compose.Sequential{resources.Definitions(definitions), &reconciler{boots: make(map[string]*attempt)}}
}

// A boot is remembered only to verify an approved handoff or prevent a replay.
// No pass inherits permission to start a new handoff.
type reconciler struct {
	boots map[string]*attempt
}

func (r *reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return base.Result{}, err
	}
	requests, err := inventory(ctx, api)
	if err != nil {
		return result(ctx, "list TalosEnrollment", err)
	}
	devices := make(tunnels)
	defer devices.close()
	var results []base.Result
	var failures []error
	for i := range requests {
		if ctx.Err() != nil {
			return base.Result{}, ctx.Err()
		}
		req := &requests[i]
		err := r.reconcile(ctx, req, requests, devices)
		got, err := result(ctx, "TalosEnrollment/"+req.name, err)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		results = append(results, got)
	}
	for name, boot := range r.boots {
		if !requests.contains(name) || boot.expired() {
			boot.clear()
			delete(r.boots, name)
		}
	}
	return compose.Merge(results...), errors.Join(append(failures, ctx.Err())...)
}

func (r *reconciler) reconcile(ctx context.Context, req *request, all requests, devices tunnels) error {
	t, err := req.resolve(ctx, all)
	if err != nil {
		return err
	}
	defer clear(t.config)
	boot := r.boots[req.name]
	if boot != nil && !boot.matches(t) {
		return blocked("the enrollment changed during a boot, verify the host before continuing")
	}
	err = t.installed(ctx, devices, boot)
	if err == nil {
		if boot != nil {
			boot.clear()
			delete(r.boots, req.name)
		}
		return nil
	}
	// A TLS error, denied read or any reply over the permanent route stops
	// provisioning. A timeout alone cannot justify a disk operation.
	if !errors.Is(err, errNoConnection) || ctx.Err() != nil {
		return err
	}
	if boot != nil {
		return boot.resume(ctx, t)
	}
	if t.provisioning == nil {
		return unknown("cannot reach Talos on Machine/%s through NetworkMember/%s", req.Machine, req.Network.AccessFrom)
	}
	return r.provision(ctx, t)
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
