// Package operator composes the reconcilers run by the in-cluster operator.
package operator

import (
	"context"
	"slices"
	"time"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/chart"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/controller"
	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/etcd"
	"github.com/theking90000/chomage/packages/firewall"
	"github.com/theking90000/chomage/packages/flux"
	"github.com/theking90000/chomage/packages/git-sync"
	"github.com/theking90000/chomage/packages/identity"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/machine"
	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/secrets"
	"github.com/theking90000/chomage/packages/storagepool"
	"github.com/theking90000/chomage/packages/talos"
	"github.com/theking90000/chomage/packages/talosenrollment"
)

// New returns the independent reconcilers run by every replica.
func New(path string) base.Reconciler {
	consumers := gitsync.New()
	if path != "" {
		consumers = identity.Mounted(path, compose.Parallel{consumers, secrets.New()})
	}
	return compose.Parallel{
		compose.Sequential{chart.Resources(), chart.New()},
		credentials.New(),
		identity.Resources(),
		machine.New(),
		kubernetes.New(),
		etcd.New(),
		talos.New(),
		network.Resources(),
		talosenrollment.Resources(),
		flux.New(),
		consumers,
	}
}

// TalosWriters runs both full-configuration writers serially on the leader.
func TalosWriters() (base.Reconciler, controller.Config) {
	return talosWriters(firewall.Policies(), firewall.Rules(), storagepool.New())
}

const writerTimeout = time.Minute

type timedWriter struct{ base.Reconciler }

func (w timedWriter) Reconcile(ctx context.Context) (base.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, writerTimeout)
	defer cancel()
	return w.Reconciler.Reconcile(ctx)
}

func talosWriters(policies, rules, pools base.Reconciler) (base.Reconciler, controller.Config) {
	// Start each timeout only when the previous writer has returned.
	writers := compose.Group{timedWriter{policies}, timedWriter{rules}, timedWriter{pools}}
	return writers, controller.Config{
		WakeOnReconnect: true,
		Interval:        30 * time.Second,
		Timeout:         time.Duration(len(writers)) * writerTimeout,
		Watches:         slices.Concat(firewall.Watches(), storagepool.Watches(), firewall.PolicyWatches()),
	}
}

func Watches(identityPath string) []controller.Watch {
	watches := slices.Concat(chart.Watches(), flux.Watches(), gitsync.Watches(), credentials.Watches())
	if identityPath != "" {
		watches = append(watches, secrets.Watches()...)
	}
	return watches
}
