// Package probe exercises the same reconciler natively and in a reactor.
package probe

import (
	"context"
	"errors"

	"github.com/theking90000/chomage/base"
)

type Reconciler struct {
	passes int
}

func (r *Reconciler) Reconcile(context.Context) (base.Result, error) {
	r.passes++
	switch r.passes {
	case 1:
		return base.Result{State: base.Unknown}, nil
	case 2:
		return base.Result{State: base.Pending, Message: "waiting…"}, nil
	case 3:
		return base.Result{State: base.Blocked, Message: "no access"}, nil
	case 4:
		return base.Result{State: base.Converged, Message: "verified"}, nil
	default:
		return base.Result{State: base.Converged, Message: "ignore"}, errors.New("échec")
	}
}
