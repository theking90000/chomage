package installation

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/infrastructure/machines/peering"
)

// Networks applies the same ordinary host edits with or without a pending
// worker. Missing authorization is an inspection, never a dry-run RPC.
func Networks(ctx context.Context, c intent.Config, a observe.Access, hosts map[string]observe.HostNetwork, keys *profile.Session, verify func(context.Context) error, opts Options) ([]string, error) {
	var authorize func(context.Context, string) error
	if !opts.PlanOnly {
		authorize = func(ctx context.Context, host string) error {
			opts.step("Reconciling network and API ingress rules on " + host)
			return verify(ctx)
		}
	}
	return peering.Networks(ctx, c, a, hosts, func(name string, raw []byte, host observe.HostNetwork) ([]byte, error) {
		return keys.ExistingNetworks(raw, c, name, host.Prepared, host.Evidence.Previous)
	}, authorize)
}

// beforeJoin runs once for the verified membership. A partial admission
// changes the per-host network target, never the set of members queried.
func beforeJoin(ctx context.Context, i *installer, current intent.Config) (string, error) {
	a, err := observe.InDirectory(current, i.dir)
	if err != nil {
		return "", err
	}
	hosts, err := a.ExistingNetworks(ctx, current, i.desired.Tunnel)
	if err != nil {
		return "", err
	}
	prepared := ""
	for _, host := range hosts {
		if host.Prepared != "" {
			prepared = host.Prepared
		}
	}
	changes, err := Networks(ctx, current, a, hosts, i.keys, i.verify, i.opts)
	if err != nil || len(changes) == 0 {
		return prepared, err
	}
	if i.opts.PlanOnly {
		state := intent.Installation{Machines: current.Machines, Joining: prepared}
		return "", Need{"Reconcile network and API ingress on " + strings.Join(changes, ", ") +
			" before checking worker admission for " + strings.Join(state.Workers(i.desired), ", ")}
	}
	i.opts.step("Verifying existing hosts after network changes")
	wait, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	for {
		after, err := a.ExistingNetworks(wait, current, i.desired.Tunnel)
		if err != nil {
			return "", err
		}
		ready := true
		for name, prior := range hosts {
			now := after[name]
			if prior.Boot != now.Boot || prior.Prepared != now.Prepared || now.Evidence == nil {
				return "", errors.New("existing boot or worker peer changed during network reconciliation")
			}
			if now.Evidence.Previous != nil || now.Evidence.AdditionalDrift {
				ready = false
			}
		}
		if ready {
			return prepared, nil
		}
		select {
		case <-wait.Done():
			return "", errors.New("network changes unconfirmed, check existing hosts before worker admission")
		case <-time.After(time.Second):
		}
	}
}
