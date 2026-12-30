package network

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"reflect"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/resources"
)

//go:embed crds/*.yaml
var definitions embed.FS

// Resources maintains only the Network and NetworkMember CRDs.
func Resources() base.Reconciler { return resources.Definitions(definitions) }

// New maintains both definitions and the public view of each NetworkMember.
func New() base.Reconciler {
	return compose.Sequential{Resources(), reconciler{}}
}

type reconciler struct{}

type status struct {
	Revision  string   `json:"revision"`
	PublicKey string   `json:"publicKey"`
	Topology  Topology `json:"topology"`
}

func (g *group) views(ctx context.Context) (map[string]status, error) {
	r, err := g.plan(ctx)
	if err != nil {
		return nil, err
	}
	views := make(map[string]status, len(r.members))
	for _, name := range r.order {
		views[name] = status{PublicKey: r.members[name].PublicKey, Topology: r.topology(name)}
	}
	revision, err := g.revision(views)
	if err != nil {
		return nil, err
	}
	for name, s := range views {
		s.Revision = revision
		views[name] = s
	}
	slog.DebugContext(ctx, "Derived WireGuard topology", "network", g.network.GetName(), "members", len(views), "revision", revision)
	return views, nil
}

func (reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return base.Result{}, err
	}
	groups, err := observe(ctx, api)
	if err != nil {
		return base.Result{}, err
	}
	var results []base.Result
	for network, g := range groups {
		views, err := g.views(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return base.Result{}, ctx.Err()
			}
			results = append(results, base.Result{State: base.Blocked, Message: fmt.Sprintf("Network/%s: %v", network, err)})
		}
		for name, obj := range g.members {
			// A blocked network has no usable views. Withdraw any stale status.
			var want map[string]any
			if views != nil {
				s := views[name]
				want, err = runtime.DefaultUnstructuredConverter.ToUnstructured(&s)
				if err != nil {
					return base.Result{}, err
				}
			}
			actual, _ := obj.Object["status"].(map[string]any)
			if reflect.DeepEqual(actual, want) {
				continue
			}
			if want == nil {
				delete(obj.Object, "status")
			} else {
				obj.Object["status"] = want
			}
			// UpdateStatus preserves spec and requires the observed resource version.
			_, err = api.Resource(members).UpdateStatus(ctx, obj, metav1.UpdateOptions{})
			if apierrors.IsConflict(err) || apierrors.IsNotFound(err) {
				results = append(results, base.Result{State: base.Pending, Message: "NetworkMember/" + name + " changed during publication"})
				continue
			}
			if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
				results = append(results, base.Result{State: base.Blocked, Message: "update NetworkMember/" + name + " status: access denied"})
				continue
			}
			if err != nil {
				return base.Result{}, err
			}
			slog.DebugContext(ctx, "Updated NetworkMember status", "network", network, "member", name, "revision", views[name].Revision)
			results = append(results, base.Result{State: base.Pending})
		}
	}
	return compose.Merge(results...), nil
}

// ErrIncomplete means the requested declarations or published views are unavailable.
var ErrIncomplete = errors.New("network view unavailable")

// Current reads a coherent publication without access to any private key.
func Current(ctx context.Context, name string) (View, error) {
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return View{}, err
	}
	groups, err := observe(ctx, api)
	if apierrors.IsNotFound(err) {
		return View{}, ErrIncomplete
	}
	if err != nil {
		return View{}, err
	}
	for _, g := range groups {
		if g.members[name] == nil || g.network == nil {
			continue
		}
		return g.current(name)
	}
	return View{}, ErrIncomplete
}

func (g *group) current(name string) (View, error) {
	views := make(map[string]status, len(g.members))
	for member, obj := range g.members {
		raw, ok := obj.Object["status"].(map[string]any)
		var s status
		if !ok || runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &s) != nil {
			return View{}, ErrIncomplete
		}
		views[member] = s
	}
	revision, err := g.revision(views)
	if err != nil {
		return View{}, err
	}
	for _, s := range views {
		if s.Revision != revision {
			return View{}, ErrIncomplete
		}
	}
	subnet, _, _ := unstructured.NestedString(g.network.Object, "spec", "subnet")
	prefix, err := netip.ParsePrefix(subnet)
	if err != nil {
		return View{}, ErrIncomplete
	}
	m, err := memberSpec(g.members[name])
	if err != nil {
		return View{}, err
	}
	m.PublicKey = views[name].PublicKey
	return View{Subnet: prefix, Revision: revision, Member: m, Topology: views[name].Topology}, nil
}

// DeclaredAddress checks a member's unique assignment on the management
// network without requiring topology status or decrypting WireGuard keys.
func DeclaredAddress(ctx context.Context, management, name string) (netip.Addr, error) {
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return netip.Addr{}, err
	}
	groups, err := observe(ctx, api)
	if err != nil {
		return netip.Addr{}, err
	}
	for _, g := range groups {
		if g.network == nil || g.members[management] == nil || g.members[name] == nil || management == name {
			continue
		}
		subnet, _, _ := unstructured.NestedString(g.network.Object, "spec", "subnet")
		specs := make(map[string]Member, len(g.members))
		for member, obj := range g.members {
			specs[member], err = memberSpec(obj)
			if err != nil {
				return netip.Addr{}, err
			}
		}
		if _, _, err := assignments(subnet, specs); err != nil {
			return netip.Addr{}, err
		}
		return netip.ParseAddr(specs[name].Address)
	}
	return netip.Addr{}, fmt.Errorf("NetworkMember/%s missing from the management network", name)
}
