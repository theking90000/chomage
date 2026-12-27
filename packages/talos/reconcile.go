// Package talos reconciles Talos enrollment.
// Every pass starts with a private observation, including after a lost reply.
package talos

import (
	"context"
	"errors"
	"net/netip"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/machine"
	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/talos/internal/debian"
)

type Reconciler struct{}

type target struct {
	object       *unstructured.Unstructured
	provisioning *machine.Provisioning
	node, from   network.View
}

func (Reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return base.Result{}, err
	}

	var results []base.Result
	var failures []error
	// TODO: not designed. Discover the complete set of targets explicitly
	// selected for enrollment through Resources. A Machine alone requests
	// no installation, even when it declares provisioning access.
	for _, o := range selectedMachines {
		if ctx.Err() != nil {
			return base.Result{}, ctx.Err()
		}
		t, err := readTarget(ctx, o)
		var r base.Result
		if err == nil {
			r, err = t.reconcile(ctx, api)
		}
		switch {
		case errors.Is(err, errEvidence), errors.Is(err, network.ErrIncomplete), errors.Is(err, debian.ErrIncomplete):
			r = base.Result{State: base.Unknown, Message: err.Error()}
		case errors.Is(err, errConflict), errors.Is(err, errBusy), errors.Is(err, errConfig),
			errors.Is(err, debian.ErrUnsupported), errors.Is(err, debian.ErrPrerequisite), errors.Is(err, debian.ErrIdentity):
			r = base.Result{State: base.Blocked, Message: err.Error()}
		case err != nil:
			failures = append(failures, err)
			continue
		}
		if r.Message != "" {
			r.Message = o.GetNamespace() + "/" + o.GetName() + ": " + r.Message
		}
		results = append(results, r)
	}
	return compose.Merge(results...), errors.Join(append(failures, ctx.Err())...)
}

func readTarget(ctx context.Context, o *unstructured.Unstructured) (target, error) {
	ns := o.GetNamespace()
	var spec machine.Spec
	raw, ok := o.Object["spec"].(map[string]any)
	if !ok || o.GetUID() == "" || ns == "" || o.GetResourceVersion() == "" || o.GetDeletionTimestamp() != nil ||
		runtime.DefaultUnstructuredConverter.FromUnstructuredWithValidation(raw, &spec, true) != nil {
		return target{}, errEvidence
	}

	// TODO: not designed. Resolve the node and client members for this
	// enrollment through Resources. Rule out competing assignments across
	// the complete set of targets before using either identity.
	if !exclusiveAssignment || nodeMember == clientMember {
		return target{}, errConflict
	}
	node, err := network.Current(ctx, ns, nodeMember)
	if err != nil {
		return target{}, err
	}
	from, err := network.Current(ctx, ns, clientMember)
	if err != nil {
		return target{}, err
	}
	ep, err := netip.ParseAddrPort(node.Endpoint)
	if err != nil || ep.Port() != 51820 || node.Network != from.Network ||
		node.Key == "" || from.Key == "" || node.Key == from.Key {
		return target{}, errConflict
	}
	if node.Revision != from.Revision {
		return target{}, errEvidence
	}
	return target{o, spec.Provisioning, node, from}, nil
}

func (t target) recheck(ctx context.Context, api dynamic.Interface) error {
	o, err := api.Resource(machine.Machines).Namespace(t.object.GetNamespace()).Get(ctx, t.object.GetName(), metav1.GetOptions{})
	if err != nil {
		return err
	}
	fresh, err := readTarget(ctx, o)
	if err != nil {
		return err
	}
	// TODO: not designed. Recheck the enrollment itself, including the
	// target and member selections. Their declarations can be unchanged
	// even after the request is withdrawn.
	if !sameEnrollment || o.GetUID() != t.object.GetUID() ||
		o.GetResourceVersion() != t.object.GetResourceVersion() || fresh.node.Revision != t.node.Revision {
		return errEvidence
	}
	return nil
}

func (t target) reconcile(ctx context.Context, api dynamic.Interface) (base.Result, error) {
	// TODO: not designed. Read the protected target binding and current
	// authority to observe this Machine. Establish whether there is an
	// outstanding authorized RAM boot or positive permission to inspect a
	// provisional host. Neither proves which OS currently runs.
	if !mayObserve || !completeMachineInventory {
		return base.Result{}, errEvidence
	}
	if conflictingEvidence || outstandingBoot && provisionalTarget {
		return base.Result{}, errConflict
	}

	s, err := t.installed(ctx)
	if err != nil {
		return base.Result{}, err
	}
	probe, cancel := context.WithTimeout(ctx, 10*time.Second)
	_, err = s.bootID(probe)
	cancel()
	if err == nil {
		defer s.close()
		return t.verify(ctx, api, s, enrolledHost)
	}
	s.close()
	if ctx.Err() != nil {
		return base.Result{}, ctx.Err()
	}
	// Any reply on the permanent path, even a rejected TLS handshake
	// or denied read, rules out switching to a provisioning credential.
	if s.connected.Load() {
		return base.Result{}, errEvidence
	}

	// No reply is never proof of absence. Only independently verified,
	// mutually exclusive evidence permits another observation path.
	switch {
	case outstandingBoot:
		return t.install(ctx, api, enrolledHost, s.ca)
	case provisionalTarget && t.provisioning != nil:
		return t.boot(ctx, api, t.provisioning.SSH)
	default:
		return base.Result{}, errEvidence
	}
}

func (t target) verify(ctx context.Context, api dynamic.Interface, s session, h host) (base.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	boot, err := s.inspect(ctx, h, false)
	if err != nil {
		return base.Result{}, err
	}
	if result, err := t.peers(ctx, api, s, boot); err != nil || result.State != base.Converged {
		return result, err
	}
	again, err := s.bootID(ctx)
	if err != nil || again != boot {
		return base.Result{}, errEvidence
	}
	// TODO: not designed. Verify current upstream protection of the
	// physical interface, including spoofed traffic and the boot window.
	if !uplinkProtected {
		return base.Result{}, errEvidence
	}
	if err := t.recheck(ctx, api); err != nil {
		return base.Result{}, err
	}
	return base.Result{State: base.Converged}, nil
}
