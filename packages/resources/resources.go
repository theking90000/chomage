// Package resources reconciles the local, ephemeral CRD API server.
package resources

import (
	"cmp"
	"context"

	"github.com/theking90000/chomage/base"
)

// ServerState describes the availability of the local CRD API.
type ServerState uint8

const (
	Unknown ServerState = iota // Includes a server that may still be starting.
	Absent
	Serving
)

// Reconciler maintains a local API server for the lifetime of the host.
type Reconciler struct {
	// Probe reports Serving only after verifying the intended server's
	// CRD API. A failed connection alone cannot establish absence.
	Probe func(context.Context) (ServerState, error)
	// Launch must recheck ownership, authority and absence before starting.
	Launch func(context.Context) error
}

func (r Reconciler) observe(ctx context.Context) (ServerState, error) {
	if err := ctx.Err(); err != nil {
		return Unknown, err
	}
	state, err := r.Probe(ctx)
	return state, cmp.Or(err, ctx.Err())
}

func (r Reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	if r.Probe == nil || r.Launch == nil {
		return base.Result{State: base.Blocked, Message: "Local API server is not configured"}, nil
	}
	state, err := r.observe(ctx)
	if err != nil {
		return base.Result{}, err
	}
	if state == Serving {
		return base.Result{State: base.Converged, Message: "API server is serving"}, nil
	}
	if state == Absent {
		if err := r.Launch(ctx); err != nil {
			return base.Result{}, err
		}
		state, err = r.observe(ctx)
		if err != nil {
			return base.Result{}, err
		}
		switch state {
		case Serving:
			return base.Result{State: base.Pending, Message: "API server started and is serving"}, nil
		case Absent:
			return base.Result{State: base.Blocked, Message: "API server is absent after launch"}, nil
		}
	}
	return base.Result{State: base.Unknown, Message: "Cannot verify API server state"}, nil
}
