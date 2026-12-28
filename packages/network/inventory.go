package network

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/network/topology"
)

var (
	version  = schema.GroupVersion{Group: "networking.chomage.dev", Version: "v1"}
	networks = version.WithResource("networks")
	members  = version.WithResource("networkmembers")
)

type group struct {
	network *unstructured.Unstructured
	members map[string]*unstructured.Unstructured
}

// Membership is determined solely by spec.network.
func observe(ctx context.Context, api dynamic.Interface, name string) (*group, error) {
	nets, err := api.Resource(networks).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	all, err := api.Resource(members).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	if nets.GetContinue() != "" || all.GetContinue() != "" {
		return nil, ErrIncomplete
	}

	groups := map[string]*group{}
	for i := range nets.Items {
		n := &nets.Items[i]
		if n.GetNamespace() != "" || n.GetName() == "" || groups[n.GetName()] != nil {
			return nil, ErrIncomplete
		}
		groups[n.GetName()] = &group{network: n, members: map[string]*unstructured.Unstructured{}}
	}
	var selected *group
	for i := range all.Items {
		m := &all.Items[i]
		parent, ok, err := unstructured.NestedString(m.Object, "spec", "network")
		if err != nil || !ok || parent == "" || m.GetNamespace() != "" || m.GetName() == "" {
			return nil, ErrIncomplete
		}
		g := groups[parent]
		if g == nil {
			continue
		}
		if g.members[m.GetName()] != nil {
			return nil, ErrIncomplete
		}
		g.members[m.GetName()] = m
		if m.GetName() == name {
			selected = g
		}
	}
	if selected == nil {
		return nil, ErrIncomplete
	}
	return selected, nil
}

// Include derived public keys so rotating a Credential changes the revision.
func (g *group) revision(resolved map[string]Member) (string, error) {
	h := sha256.New()
	enc := json.NewEncoder(h)
	add := func(o *unstructured.Unstructured) error {
		if o.GetUID() == "" || o.GetResourceVersion() == "" || o.GetDeletionTimestamp() != nil {
			return ErrIncomplete
		}
		return enc.Encode([]any{o.GetName(), o.GetUID(), o.Object["spec"]})
	}
	if err := add(g.network); err != nil {
		return "", err
	}
	for _, name := range slices.Sorted(maps.Keys(g.members)) {
		if err := add(g.members[name]); err != nil {
			return "", err
		}
		if err := enc.Encode(resolved[name].PublicKey); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("sha256:%x", h.Sum(nil)), nil
}

func (g *group) plan(ctx context.Context) (routing, error) {
	subnet, ok, err := unstructured.NestedString(g.network.Object, "spec", "subnet")
	if err != nil || !ok {
		return routing{}, ErrIncomplete
	}
	specs := make(map[string]Member, len(g.members))
	for name, o := range g.members {
		raw, ok := o.Object["spec"].(map[string]any)
		var m Member
		if !ok || runtime.DefaultUnstructuredConverter.FromUnstructuredWithValidation(raw, &m, true) != nil {
			return routing{}, ErrIncomplete
		}
		private, err := credentials.Resolve(ctx, credentials.Ref{Name: m.Key})
		if err == nil {
			m.PublicKey, err = topology.PublicKey(private)
			clear(private)
		}
		if err != nil {
			slog.DebugContext(ctx, "Cannot derive WireGuard public key", "network", m.Network, "member", name, "credential", m.Key)
			return routing{}, fmt.Errorf("member %s, Credential %s: %w", name, m.Key, err)
		}
		slog.DebugContext(ctx, "Derived WireGuard public key", "network", m.Network, "member", name, "credential", m.Key)
		specs[name] = m
	}
	return plan(subnet, specs)
}
