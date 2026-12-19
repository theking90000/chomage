// Package installation compares declared machines with authenticated
// Talos, Kubernetes and Debian evidence. No progress is written to Git.
package installation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"sync/atomic"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/machines/commission"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/gitaccess"
	"golang.org/x/sys/unix"
)

type Options struct {
	PlanOnly bool
	Progress io.Writer
	Step     func(string)
}

func (o Options) step(label string) {
	if o.Step != nil {
		o.Step(label)
	}
}

type installer struct {
	// desired is never replaced with an observation. The source verifier
	// checks this exact declaration and its encrypted keys before each write.
	desired intent.Config
	verify  func(context.Context) error
	keys    *profile.Session
	dir     string
	ui      terminal
	ops     operations
	opts    Options
}

func supported(c intent.Config) error {
	if c.GitOps == nil || !c.GitOps.SingleBranch() || len(c.ControlPlanes()) != 1 || len(c.Retired) > 0 ||
		c.Cluster.Talos != talosconfig.Version || c.Cluster.Kubernetes != "v1.37.1" || c.Cluster.Flux != "v2.10.2" {
		return errors.New("automatic installation requires one control plane, supported component versions and a private main branch")
	}
	if len(c.Machines) > 1 && c.Tunnel == nil {
		return errors.New("workers need a Tunnel")
	}
	return c.DeliveryPrerequisites()
}

func lockCheckout(root string) (*os.File, error) {
	lock, err := os.OpenFile(root, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, errors.New("use the instance checkout root")
	}
	if unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		lock.Close()
		return nil, errors.New("another operation owns this checkout")
	}
	return lock, nil
}

// FromCheckout binds the clean checkout to the read-only Flux identity.
func FromCheckout(repo gitaccess.Checkout, c intent.Config, dir string) Source {
	remote := gitaccess.Remote{Directory: repo.Directory(), Profile: dir, URL: c.GitOps.Repository}
	return Source{Desired: c, checkout: repo, head: remote.Head}
}

// Resolve returns an in-memory view for the platform reconciler. API addresses
// and CA pins were authenticated before opening the operator transport.
func (s Source) Resolve(ctx context.Context, c intent.Config, dir string, keys *profile.Session, opts Options) (intent.Config, error) {
	lock, err := lockCheckout(s.checkout.Directory())
	if err != nil {
		return intent.Config{}, err
	}
	defer lock.Close()
	opts.step("Verifying local credentials and remote main")
	if err = keys.Verify(s.checkout.Directory(), s.Desired); err != nil {
		return intent.Config{}, err
	}
	if err = s.Verify(ctx); err != nil {
		return intent.Config{}, err
	}
	i := installer{desired: c, keys: keys, dir: dir, verify: s.Verify, ops: realOperations(), ui: terminal{out: opts.Progress}, opts: opts}
	return i.run(ctx)
}

// Scope the native installer to verified members and at most one joining
// guest. Network assignments for other declarations are not yet active.
func (i *installer) view(nodes map[string]intent.Machine, uid string) intent.Config {
	c := i.desired
	c.Cluster.Trust.SystemUID = uid
	c.Cluster.Trust.Pending, c.Cluster.Trust.Joining = "", ""
	c.Machines = maps.Clone(nodes)
	if c.Tunnel != nil {
		t := *c.Tunnel
		t.Peers = maps.Clone(t.Peers)
		for n := range t.Peers {
			if _, ok := nodes[n]; !ok {
				delete(t.Peers, n)
			}
		}
		c.Tunnel = &t
	}
	return c
}

// Need is a plan finding. It never grants permission to contact Debian or
// execute a write, and never transitions directly to a destructive operation.
type Need struct{ Description string }

func (n Need) Error() string { return n.Description }

func (i *installer) run(ctx context.Context) (intent.Config, error) {
	c := i.desired
	if err := supported(c); err != nil {
		return intent.Config{}, err
	}
	if err := c.ValidateAccess(); err != nil {
		return intent.Config{}, err
	}
	hub := c.ControlPlanes()[0]
	seen := map[string]intent.Machine{}
	// Prove the hub before querying spokes through its API. Even if Talos
	// cannot be reached, an existing Kubernetes identity bars a hub install.
	i.opts.step("Verifying the Talos control plane")
	primary, machineErr := i.ops.machine(ctx, c, i.dir, hub)
	if machineErr != nil && !errors.Is(machineErr, observe.ErrTalosUnavailable) {
		return intent.Config{}, machineErr
	}
	i.opts.step("Reading Kubernetes cluster membership")
	live, kubeErr := i.ops.membership(ctx, c, i.dir)
	if kubeErr != nil && !errors.Is(kubeErr, observe.ErrKubernetesUnavailable) {
		return intent.Config{}, kubeErr
	}
	if machineErr != nil {
		if kubeErr == nil || c.Cluster.Trust.SystemUID != "" {
			return intent.Config{}, fmt.Errorf("%s is an existing control plane, refusing replacement while Talos is unavailable", hub)
		}
		if i.opts.PlanOnly {
			return intent.Config{}, Need{"Verify Debian on " + hub + " before planning disk installation"}
		}
		var err error
		i.opts.step("Checking the Debian installation target over SSH")
		primary, err = i.discoverDebian(ctx, hub)
		if err != nil {
			return intent.Config{}, err
		}
	}
	seen[hub] = primary
	if kubeErr != nil {
		var err error
		i.opts.step("Checking control plane initialization")
		live, err = i.commission(ctx, i.view(seen, ""), machineErr != nil)
		if err != nil {
			return intent.Config{}, err
		}
	} else if len(live.Nodes) == 0 {
		// The API is answering but the kubelet may still be registering.
		initialUID := live.UID
		var err error
		live, err = i.waitControlPlane(ctx, i.view(seen, ""))
		if err != nil {
			return intent.Config{}, err
		}
		if live.UID != initialUID {
			return intent.Config{}, commission.ErrIdentity
		}
	}
	if !intent.UUID(live.UID) || live.Nodes[hub] != primary.Identity.UUID {
		return intent.Config{}, fmt.Errorf("expected control plane %s with matching Talos identity, Kubernetes reported %d nodes without a verified match", hub, len(live.Nodes))
	}
	// First verify every registered member. No failed read of an existing
	// node can put it on the installation path.
	for _, name := range c.Names() {
		uuid, ok := live.Nodes[name]
		if !ok || name == hub {
			continue
		}
		i.opts.step("Verifying registered Talos worker " + name)
		m, err := i.ops.machine(ctx, c, i.dir, name)
		if err != nil || m.Identity.UUID != uuid {
			return intent.Config{}, fmt.Errorf("cannot verify registered worker %s, refusing replacement", name)
		}
		seen[name] = m
	}
	// Enroll reachable relays before any clients that depend on them.
	pending := c.Names()
	if t := c.Tunnel; t != nil {
		slices.SortStableFunc(pending, func(a, b string) int {
			left, right := t.Members[t.Peers[a].Address].Relay, t.Members[t.Peers[b].Address].Relay
			if left == right {
				return 0
			}
			if left {
				return -1
			}
			return 1
		})
	}
	for _, name := range pending {
		if _, ok := seen[name]; ok {
			continue
		}
		if i.opts.PlanOnly {
			return intent.Config{}, Need{"Check and join worker " + name}
		}
		if err := i.join(ctx, seen, live.UID, name); err != nil {
			return intent.Config{}, err
		}
	}
	resolved := i.view(seen, live.UID)
	if err := resolved.Validate(); err != nil {
		return intent.Config{}, err
	}
	return resolved, ctx.Err()
}

// One final source check per remote dispatch. An ambiguous response is
// followed only by readback. A later run starts with live discovery.
func (i *installer) once() func(context.Context) error {
	var used atomic.Bool
	return func(ctx context.Context) error {
		if i.opts.PlanOnly || !used.CompareAndSwap(false, true) {
			return errRevision
		}
		return i.verify(ctx)
	}
}
