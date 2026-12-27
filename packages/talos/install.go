package talos

import (
	"context"
	"errors"
	"time"

	"github.com/siderolabs/talos/pkg/machinery/api/machine"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
)

// Applying the full config replaces the temporary peer. Even a successful
// reply needs a fresh authenticated observation over the permanent route.
func (t target) install(ctx context.Context, api dynamic.Interface, h host, ca []byte) (base.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	s, err := t.maintenance(ctx)
	if err != nil {
		return base.Result{}, err
	}
	defer s.close()
	boot, err := s.inspect(ctx, h, true)
	if err != nil {
		return base.Result{}, err
	}

	payload, err := t.installConfig(h, ca)
	if err != nil {
		return base.Result{}, err
	}
	defer clear(payload)
	if err := t.recheck(ctx, api); err != nil {
		return base.Result{}, err
	}
	again, err := s.inspect(ctx, h, true)
	if err != nil {
		return base.Result{}, err
	}
	if again != boot {
		return base.Result{}, errConflict
	}

	// TODO: not designed. Recheck the external ingress guard and consume
	// explicit one-use erase approval for this machine, hardware, disk,
	// maintenance boot, current declarations and exact payload. A previous
	// dispatch must bar another, including after process loss.
	if !approvedErase {
		return base.Result{State: base.Blocked, Message: "need approval to erase the verified disk"}, nil
	}
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	_, err = s.ApplyConfiguration(ctx, &machine.ApplyConfigurationRequest{
		Mode: machine.ApplyConfigurationRequest_AUTO, Data: payload,
	})
	if ctx.Err() != nil {
		return base.Result{}, ctx.Err()
	}
	switch status.Code(err) {
	case codes.OK, codes.Unavailable, codes.DeadlineExceeded:
		return base.Result{State: base.Pending, Message: "verify the installed boot via the permanent member"}, nil
	default:
		return base.Result{}, errors.New("Talos installation request failed, reobserve before further action")
	}
}
