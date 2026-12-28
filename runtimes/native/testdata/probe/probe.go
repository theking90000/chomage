// Package probe exercises the same reconciler directly and in a subprocess.
package probe

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/theking90000/chomage/base"
)

type Environment struct {
	Offline bool `json:"offline,omitempty"`
}

type probeKey struct{}

func WithAccess(ctx context.Context, env Environment) context.Context {
	return context.WithValue(ctx, probeKey{}, env)
}

type Reconciler struct {
	Required bool
	passes   int
}

func (r *Reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	r.passes++
	env, ok := ctx.Value(probeKey{}).(Environment)
	if !ok && r.Required {
		return base.Result{}, errors.New("probe requires environment")
	}
	if env.Offline {
		return base.Result{State: base.Blocked}, nil
	}
	switch r.passes {
	case 1:
		return base.Result{State: base.Unknown}, nil
	case 2:
		if len(os.Args) > 1 && os.Args[1] == "wait" {
			time.Sleep(time.Minute)
		}
		return base.Result{State: base.Pending, Message: "waiting…"}, nil
	case 3:
		return base.Result{State: base.Blocked, Message: "no access"}, nil
	case 4:
		return base.Result{State: base.Converged, Message: "verified"}, nil
	default:
		return base.Result{State: base.Converged, Message: "ignore"}, errors.New("échec")
	}
}
