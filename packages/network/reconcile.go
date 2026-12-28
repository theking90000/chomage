package network

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"log/slog"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/resources"
)

//go:embed crds/*.yaml
var definitions embed.FS

// New reconciles only the Network and NetworkMember definitions.
func New() base.Reconciler { return resources.Definitions(definitions) }

// ErrIncomplete means the requested declarations could not be resolved.
var ErrIncomplete = errors.New("network view unavailable")

// Current derives a member's view from the supplied inventory.
// Callers combining views must use the same network and revision.
func Current(ctx context.Context, name string) (View, error) {
	if len(validation.IsDNS1123Subdomain(name)) != 0 {
		return View{}, ErrIncomplete
	}
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return View{}, err
	}
	g, err := observe(ctx, api, name)
	if apierrors.IsNotFound(err) {
		return View{}, ErrIncomplete
	}
	if err != nil {
		return View{}, err
	}
	r, err := g.plan(ctx)
	if err != nil {
		return View{}, fmt.Errorf("network %s: %w", g.network.GetName(), err)
	}
	revision, err := g.revision(r.members)
	if err != nil {
		return View{}, err
	}
	view := View{Subnet: r.subnet, Revision: revision, Member: r.members[name], Topology: r.topology(name)}
	slog.DebugContext(ctx, "Derived WireGuard topology", "network", view.Network, "member", name,
		"members", len(r.members), "peers", len(view.Topology.Peers), "revision", revision)
	return view, nil
}
