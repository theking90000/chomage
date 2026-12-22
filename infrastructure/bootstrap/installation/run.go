// Package installation compares declared machines with authenticated
// Talos, Kubernetes and Debian evidence. No progress is written to Git.
package installation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync/atomic"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/internal/review"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/bootstrap/versions"
	"github.com/theking90000/chomage/infrastructure/machines/commission"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/infrastructure/networking"
	"github.com/theking90000/chomage/integrations/gitaccess"
)

type Options struct {
	PlanOnly bool
	Replace  string
	Progress io.Writer
	Step     func(string)
}

func (o Options) step(label string) {
	if o.Step != nil {
		o.Step(label)
	}
}

// Credentials limits installation to verification and host configuration.
// Only explicit editors need a Git publishing identity.
type Credentials interface {
	Verify(root string, desired instance.Config) error
	MachineSSH() []byte
	MachineConfig(context.Context, instance.Config) ([]byte, error)
	PeerChange(context.Context, instance.Config, string, []byte) (talosconfig.PeerChange, error)
	ExistingNetworks([]byte, instance.Config, string, string, *networking.WireGuard) ([]byte, error)
}

type installer struct {
	// desired holds the bootstrap projection and observed trust. Source separately
	// verifies the complete checkout and its encrypted keys.
	desired           instance.Config
	replacementTarget coreapi.Machine
	verify            func(context.Context) error
	keys              Credentials
	pair              *observe.Profiles
	ui                review.Terminal
	ops               operations
	opts              Options
}

func supported(c instance.Config) error {
	if err := versions.Check(c.Cluster); err != nil {
		return err
	}
	if c.GitOps == nil || !c.GitOps.SingleBranch() || len(c.ControlPlanes()) == 0 {
		return errors.New("automatic installation requires a control plane and a private main branch")
	}
	if !c.Tunnel.HasManagementPeer() {
		return errors.New("installation requires a management Network with a private recovery peer")
	}
	return c.DeliveryPrerequisites()
}

// Reconcile verifies membership and returns the authenticated runtime view.
// PlanOnly reports the next unmet need. Apply can provision hosts and join
// members after verifying the target and obtaining any required disk approval.
func Reconcile(ctx context.Context, s gitaccess.Source, c instance.Config, pair *observe.Profiles, keys Credentials, opts Options) (instance.Config, error) {
	lock, err := gitaccess.LockCheckout(s.Directory())
	if err != nil {
		return instance.Config{}, err
	}
	defer lock.Close()
	opts.step("Verifying local credentials and remote main")
	if err = keys.Verify(s.Directory(), s.Desired); err != nil {
		return instance.Config{}, err
	}
	if err = s.Verify(ctx); err != nil {
		return instance.Config{}, err
	}
	i := installer{desired: c, keys: keys, pair: pair, verify: s.Verify, ops: realOperations(), ui: review.Terminal{Out: opts.Progress}, opts: opts}
	return i.run(ctx)
}

// Need is a plan finding. It never grants permission to contact Debian or
// execute a write, and never transitions directly to a destructive operation.
type Need struct{ Description string }

func (n Need) Error() string { return n.Description }

func (i *installer) run(ctx context.Context) (instance.Config, error) {
	c := i.desired
	if err := supported(c); err != nil {
		return instance.Config{}, err
	}
	if err := c.ValidateAccess(); err != nil {
		return instance.Config{}, err
	}
	if i.opts.Replace != "" {
		if err := i.replaceControlPlane(ctx, i.opts.Replace); err != nil {
			return instance.Config{}, err
		}
		c = i.desired
	}
	hub := c.Tunnel.Hub
	state := instance.Installation{Machines: map[string]coreapi.Machine{}}
	// Prove the hub before querying spokes through its API. Even if Talos
	// cannot be reached, an existing Kubernetes identity bars a hub install.
	i.opts.step("Verifying the Talos control plane")
	primary, machineErr := i.ops.machine(ctx, c, i.pair, hub)
	if machineErr != nil && !errors.Is(machineErr, observe.ErrTalosUnavailable) {
		return instance.Config{}, machineErr
	}
	i.opts.step("Reading Kubernetes cluster membership")
	live, kubeErr := i.ops.membership(ctx, c, i.pair)
	if len(c.ControlPlanes()) > 1 && (machineErr != nil || kubeErr != nil || len(live.Nodes) == 0) {
		return instance.Config{}, errors.Join(errors.New("verify private Talos access, Kubernetes membership and existing quorum before enrollment"), machineErr, kubeErr)
	}
	if len(c.Retired) > 0 && errors.Is(kubeErr, observe.ErrKubernetesUnavailable) {
		return instance.Config{}, fmt.Errorf("retired identities require a complete authenticated Kubernetes node list, %w", kubeErr)
	}
	if kubeErr != nil && !errors.Is(kubeErr, observe.ErrKubernetesUnavailable) {
		return instance.Config{}, fmt.Errorf("cannot verify Kubernetes membership, %w", kubeErr)
	}
	if machineErr != nil {
		if kubeErr == nil || c.Cluster.Trust.SystemUID != "" {
			return instance.Config{}, fmt.Errorf("%s is an existing control plane, refusing replacement while Talos is unavailable", hub)
		}
		if i.opts.PlanOnly {
			if err := i.requireProvisioning(hub); err != nil {
				return instance.Config{}, err
			}
			return instance.Config{}, Need{"Verify Debian on " + hub + " before planning disk installation"}
		}
		var err error
		i.opts.step("Checking the Debian installation target over SSH")
		primary, err = i.discoverDebian(ctx, hub)
		if err != nil {
			return instance.Config{}, err
		}
	}
	state.Machines[hub] = primary
	if kubeErr != nil {
		var err error
		i.opts.step("Checking control plane initialization")
		live, err = i.commission(ctx, state, machineErr != nil)
		if err != nil {
			return instance.Config{}, err
		}
	} else if len(live.Nodes) == 0 {
		// The API is answering but the kubelet may still be registering.
		initialUID := live.UID
		var err error
		live, err = i.waitControlPlane(ctx, state)
		if err != nil {
			return instance.Config{}, err
		}
		if live.UID != initialUID {
			return instance.Config{}, commission.ErrIdentity
		}
	}
	if !coreapi.UUID(live.UID) || live.Nodes[hub] != primary.Identity.UUID {
		return instance.Config{}, fmt.Errorf("expected control plane %s with matching Talos identity, Kubernetes reported %d nodes without a verified match", hub, len(live.Nodes))
	}
	// First verify every registered member. No failed read of an existing
	// node can put it on the installation path.
	var registered []string
	for _, name := range c.Names() {
		if _, ok := live.Nodes[name]; ok && name != hub {
			registered = append(registered, name)
			i.opts.step("Verifying registered Talos member " + name)
		}
	}
	verified := observe.ReadMachines(registered, func(name string) coreapi.Machine {
		m, err := i.ops.machine(ctx, c, i.pair, name)
		if err != nil {
			return coreapi.Machine{}
		}
		return m
	})
	for n, name := range registered {
		m := verified[n]
		if m.Identity.UUID == "" || m.Identity.UUID != live.Nodes[name] {
			return instance.Config{}, fmt.Errorf("cannot verify registered member %s, refusing replacement", name)
		}
		state.Machines[name] = m
	}
	state.SystemUID = live.UID
	c.Cluster.Trust.ServiceAccountIssuer = live.ServiceAccountIssuer
	i.desired.Cluster.Trust.ServiceAccountIssuer = live.ServiceAccountIssuer
	// An approved member may already be voting before its kubelet
	// registers. Only observe that boot. Never replay a disk handoff or
	// change peers while the existing voter set is uncertain.
	for _, name := range c.ControlPlanes() {
		if _, ok := state.Machines[name]; ok {
			continue
		}
		m, err := i.ops.machine(ctx, c, i.pair, name)
		if errors.Is(err, observe.ErrTalosUnavailable) {
			continue
		}
		if err != nil {
			return instance.Config{}, err
		}
		state.Joining = name
		if i.opts.PlanOnly {
			return instance.Config{}, Need{"Wait for existing control plane " + name + " to join etcd and register"}
		}
		if err := i.finishJoin(ctx, state, m, ""); err != nil {
			return instance.Config{}, err
		}
		state.Joining = ""
	}
	if len(state.Machines) != len(c.Machines) {
		i.opts.step("Checking existing networks and API ingress before member admission")
		prepared, err := i.ops.beforeJoin(ctx, i, state.View(c))
		if err != nil {
			return instance.Config{}, err
		}
		// Every successful join verifies the entire extended membership.
		// The next target starts from that evidence, never a saved stage.
		for _, name := range memberOrder(c, state.Machines, prepared) {
			state.Joining = name
			if err := i.join(ctx, state); err != nil {
				return instance.Config{}, err
			}
		}
		state.Joining = ""
	}
	resolved := state.View(c)
	if err := resolved.Validate(); err != nil {
		return instance.Config{}, err
	}
	return resolved, ctx.Err()
}

// One final source check per remote dispatch. An ambiguous response is
// followed only by readback. A later run starts with live discovery.
func (i *installer) once() func(context.Context) error {
	var used atomic.Bool
	return func(ctx context.Context) error {
		if i.opts.PlanOnly || !used.CompareAndSwap(false, true) {
			return gitaccess.ErrRevision
		}
		return i.verify(ctx)
	}
}
