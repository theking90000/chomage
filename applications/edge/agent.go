package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"time"

	"github.com/theking90000/chomage/applications/edge/topology"
	"github.com/theking90000/chomage/base"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

var edges = schema.GroupVersionResource{Group: "edge.chomage.dev", Version: "v1", Resource: "edges"}

type agent struct {
	node   string
	client dynamic.ResourceInterface
}

func inventory() ([]topology.Local, error) {
	links, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var result []topology.Local
	for _, link := range links {
		if link.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := link.Addrs()
		if err != nil {
			return nil, err
		}
		for _, addr := range addrs {
			p, err := netip.ParsePrefix(addr.String())
			if err != nil {
				return nil, err
			}
			result = append(result, topology.Local{Interface: link.Name, Address: p.Addr().Unmap()})
		}
	}
	return result, nil
}

func (a agent) Reconcile(ctx context.Context) (base.Result, error) {
	list, err := a.client.List(ctx, metav1.ListOptions{})
	if err != nil {
		return base.Result{}, err
	}
	local, err := inventory()
	if err != nil {
		return base.Result{}, err
	}
	now := time.Now()
	result := base.Result{State: base.Converged}
	var failures []error
	for i := range list.Items {
		edge := &list.Items[i]
		changed, err := a.sync(ctx, edge, local, now)
		if err != nil {
			failures = append(failures, fmt.Errorf("Edge/%s: %w", edge.GetName(), err))
		}
		if changed {
			result.State = base.Pending
		}
	}
	return result, errors.Join(failures...)
}

func member[T any](edge *u.Unstructured, section, node string) (T, error) {
	var item T
	members, _, err := u.NestedSlice(edge.Object, section, "members")
	if err != nil {
		return item, err
	}
	for _, raw := range members {
		m, ok := raw.(map[string]any)
		if ok && m["machine"] == node {
			err = runtime.DefaultUnstructuredConverter.FromUnstructured(m, &item)
			return item, err
		}
	}
	return item, nil
}

func (a agent) sync(ctx context.Context, edge *u.Unstructured, local []topology.Local, now time.Time) (bool, error) {
	m, err := member[topology.Member](edge, "spec", a.node)
	if err != nil {
		return false, err
	}
	old, err := member[topology.Observation](edge, "status", a.node)
	if err != nil {
		return false, err
	}
	var want topology.Observation
	// Omitting a previously owned item withdraws only this manager's entry.
	items := []any{}
	if m.Machine != "" {
		want = m.Resolve(local, edge.GetGeneration(), now)
		at, err := time.Parse(time.RFC3339Nano, old.At)
		previous := want
		previous.At = old.At
		if previous == old && err == nil && !now.Before(at) && now.Sub(at) < 30*time.Second {
			return false, nil
		}
		raw, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&want)
		if err != nil {
			return false, err
		}
		items = append(items, raw)
	}
	if m.Machine == "" && old.Machine == "" {
		return false, nil
	}
	patch := &u.Unstructured{Object: map[string]any{
		"apiVersion": edges.GroupVersion().String(), "kind": "Edge",
		"metadata": map[string]any{"name": edge.GetName(), "uid": string(edge.GetUID())},
		"status":   map[string]any{"members": items},
	}}
	manager := fmt.Sprintf("edge-%x", sha256.Sum256([]byte(a.node)))
	updated, err := a.client.ApplyStatus(ctx, edge.GetName(), patch, metav1.ApplyOptions{FieldManager: manager})
	if err != nil {
		return false, err
	}
	got, err := member[topology.Observation](updated, "status", a.node)
	if err != nil {
		return false, err
	}
	if got != want {
		return false, errors.New("status update not observed")
	}
	return true, nil
}
