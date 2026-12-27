package network

import (
	"context"
	"embed"
	"errors"
	"net/netip"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/resources"
)

//go:embed crds/*.yaml
var definitions embed.FS

type reconciler struct{}

func New() base.Reconciler {
	return compose.Sequential{resources.Definitions(definitions), reconciler{}}
}

// View combines a member's declaration and verified topology. Compare
// Revision when using multiple views of a network in the same decision.
type View struct {
	Subnet   netip.Prefix
	Revision string
	Member
	Status
}

func (g *group) currentRevision() (string, error) {
	revision, err := g.revision()
	if err != nil {
		return "", err
	}
	// TODO: not designed. Verify through Resources that the authenticated
	// source finished publishing this network and its entire membership
	// for these exact inputs, including any withdrawals.
	if !membershipComplete {
		return "", ErrIncomplete
	}
	return revision, nil
}

// Readers and the reconciler require the same evidence for an equal status.
func (s Status) published(o *unstructured.Unstructured) (bool, error) {
	if !s.matches(o) {
		return false, nil
	}
	// TODO: not designed. Authenticate the authorized status writer for
	// this member UID and observed status through protected Resources evidence.
	if !trustedPublisher {
		return false, ErrIncomplete
	}
	return true, nil
}

// Current verifies the published view against the entire current network.
// Unchanged views remain valid across edits to unrelated routes.
func Current(ctx context.Context, namespace, name string) (View, error) {
	if len(validation.IsDNS1123Subdomain(name)) != 0 || len(validation.IsDNS1123Label(namespace)) != 0 {
		return View{}, ErrIncomplete
	}
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return View{}, err
	}
	groups, err := observe(ctx, api, namespace)
	if apierrors.IsNotFound(err) {
		return View{}, ErrIncomplete
	}
	if err != nil {
		return View{}, err
	}
	for _, g := range groups {
		o := g.members[name]
		if o == nil {
			continue
		}
		revision, err := g.currentRevision()
		if err != nil {
			return View{}, err
		}
		r, err := g.plan()
		if err != nil {
			return View{}, ErrIncomplete
		}
		status := Status{Topology: r.topology(name)}
		ok, err := status.published(o)
		if err != nil || !ok {
			return View{}, ErrIncomplete
		}
		return View{Subnet: r.subnet, Revision: revision, Member: r.members[name], Status: status}, nil
	}
	return View{}, ErrIncomplete
}

func (reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return base.Result{}, err
	}
	groups, err := observe(ctx, api, metav1.NamespaceAll)
	if errors.Is(err, ErrIncomplete) {
		return base.Result{State: base.Unknown, Message: err.Error()}, nil
	}
	if err != nil {
		return base.Result{}, err
	}

	var results []base.Result
	var failures []error
	// TODO: not designed. Verify the source has declared the full set of
	// networks, even when both lists are empty. Independently complete
	// networks can still progress while others are loading.
	if !inventoryComplete {
		results = append(results, base.Result{State: base.Unknown, Message: "incomplete network inventory"})
	}
	for id, g := range groups {
		if ctx.Err() != nil {
			return base.Result{}, ctx.Err()
		}
		r, err := reconcile(ctx, api, id, g)
		if errors.Is(err, ErrIncomplete) {
			r = compose.Merge(r, base.Result{State: base.Unknown, Message: err.Error()})
		} else if err != nil {
			failures = append(failures, err)
			continue
		}
		if r.Message != "" {
			r.Message = id.String() + ": " + r.Message
		}
		results = append(results, r)
	}
	return compose.Merge(results...), errors.Join(append(failures, ctx.Err())...)
}

func reconcile(ctx context.Context, api dynamic.Interface, id types.NamespacedName, g *group) (base.Result, error) {
	revision, err := g.currentRevision()
	if err != nil {
		return base.Result{}, err
	}
	r, err := g.plan()
	if errors.Is(err, ErrIncomplete) {
		return base.Result{}, err
	}
	if err != nil {
		return base.Result{State: base.Blocked, Message: err.Error()}, nil
	}

	result := base.Result{State: base.Converged}
	for _, name := range r.order {
		want := Status{Topology: r.topology(name)}
		ok, err := want.published(g.members[name])
		if err != nil {
			return result, err
		}
		if ok {
			continue
		}

		// Recheck every input, including other peers, before a conditional
		// write. A changed membership invalidates the rest of this plan.
		fresh, err := observe(ctx, api, id.Namespace)
		if err != nil {
			return result, err
		}
		current, err := fresh[id].currentRevision()
		if err != nil {
			return result, err
		}
		if current != revision {
			return base.Result{State: base.Pending}, nil
		}
		o := fresh[id].members[name]
		ok, err = want.published(o)
		if err != nil {
			return result, err
		}
		if ok {
			continue
		}
		// TODO: not designed. Verify this identity owns publication of
		// this member's status and is authorized for the current inputs.
		if !mayPublish {
			return compose.Merge(result, base.Result{State: base.Blocked, Message: "missing topology publication authority"}), nil
		}
		if err := want.update(ctx, api, o); err != nil {
			return result, err
		}
		result.State = base.Pending
	}
	return result, nil
}
