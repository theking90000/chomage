package network

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"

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
func observe(ctx context.Context, api dynamic.Interface) (map[string]*group, error) {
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
		if n.GetDeletionTimestamp() != nil {
			continue
		}
		if n.GetNamespace() != "" || n.GetName() == "" || groups[n.GetName()] != nil ||
			n.GetUID() == "" || n.GetResourceVersion() == "" {
			return nil, ErrIncomplete
		}
		groups[n.GetName()] = &group{network: n, members: map[string]*unstructured.Unstructured{}}
	}
	for i := range all.Items {
		m := &all.Items[i]
		if m.GetDeletionTimestamp() != nil {
			continue
		}
		parent, ok, err := unstructured.NestedString(m.Object, "spec", "network")
		if err != nil || !ok || parent == "" || m.GetNamespace() != "" || m.GetName() == "" ||
			m.GetUID() == "" || m.GetResourceVersion() == "" {
			return nil, ErrIncomplete
		}
		g := groups[parent]
		if g == nil {
			g = &group{members: map[string]*unstructured.Unstructured{}}
			groups[parent] = g
		}
		if g.members[m.GetName()] != nil {
			return nil, ErrIncomplete
		}
		g.members[m.GetName()] = m
	}
	return groups, nil
}

// Bind every published view to the same declarations, keys and routes.
func (g *group) revision(views map[string]status) (string, error) {
	// JSON sorts the member names. Exclude resource versions and the revision itself.
	inputs := make(map[string]any, len(g.members))
	for name, obj := range g.members {
		s := views[name]
		inputs[name] = []any{obj.GetUID(), obj.Object["spec"], s.PublicKey, s.Topology}
	}
	data, err := json.Marshal([]any{g.network.GetName(), g.network.GetUID(), g.network.Object["spec"], inputs})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(data)), nil
}

func memberSpec(o *unstructured.Unstructured) (Member, error) {
	raw, ok := o.Object["spec"].(map[string]any)
	var m Member
	if !ok || runtime.DefaultUnstructuredConverter.FromUnstructuredWithValidation(raw, &m, true) != nil {
		return Member{}, ErrIncomplete
	}
	return m, nil
}

func (g *group) plan(ctx context.Context) (routing, error) {
	if g.network == nil {
		return routing{}, fmt.Errorf("missing or terminating Network")
	}
	subnet, ok, err := unstructured.NestedString(g.network.Object, "spec", "subnet")
	if err != nil || !ok {
		return routing{}, ErrIncomplete
	}
	specs := make(map[string]Member, len(g.members))
	for name, o := range g.members {
		m, err := memberSpec(o)
		if err != nil {
			return routing{}, err
		}
		text, err := credentials.Resolve(ctx, credentials.Ref{Name: m.Key})
		if err == nil {
			var raw []byte
			raw, m.PublicKey, err = topology.ParsePrivateKey(text)
			clear(raw)
			clear(text)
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
