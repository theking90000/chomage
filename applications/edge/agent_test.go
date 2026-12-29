package main

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/theking90000/chomage/applications/edge/topology"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
)

type statusWriter struct {
	dynamic.ResourceInterface
	patch *u.Unstructured
	err   error
}

func (w *statusWriter) ApplyStatus(_ context.Context, _ string, obj *u.Unstructured, opts metav1.ApplyOptions) (*u.Unstructured, error) {
	if opts.Force || opts.FieldManager == "" {
		return nil, errors.New("unexpected ownership")
	}
	w.patch = obj
	return obj, w.err
}

func TestReconcileMember(t *testing.T) {
	ctx := t.Context()
	edge := &u.Unstructured{Object: map[string]any{"spec": map[string]any{"members": []any{
		map[string]any{"machine": "paris", "interface": "wg0", "family": "IPv4"},
		map[string]any{"machine": "berlin", "address": "10.0.0.1"},
	}}}}
	edge.SetName("office")
	edge.SetUID("one")
	edge.SetGeneration(2)
	now := time.Now()
	local := []topology.Local{{Interface: "wg0", Address: netip.MustParseAddr("10.0.0.2")}}
	w := &statusWriter{err: errors.New("denied")}
	a := agent{"paris", w}
	if _, err := a.sync(ctx, edge, local, now); !errors.Is(err, w.err) {
		t.Fatal(err)
	}
	// The server might have committed the patch before the response was lost.
	edge.Object["status"] = w.patch.Object["status"]
	if members, _, _ := u.NestedSlice(edge.Object, "status", "members"); len(members) != 1 || w.patch.GetUID() != edge.GetUID() {
		t.Fatal(w.patch)
	}
	w.patch = nil
	if changed, err := a.sync(ctx, edge, local, now.Add(time.Second)); err != nil || changed || w.patch != nil {
		t.Fatal(changed, err)
	}
	w.err = nil
	if changed, err := a.sync(ctx, edge, local, now.Add(30*time.Second)); err != nil || !changed {
		t.Fatal(changed, err)
	}
	if changed, err := a.sync(ctx, edge, nil, now.Add(time.Second)); err != nil || !changed {
		t.Fatal(changed, err)
	}
	o, err := member[topology.Observation](w.patch, "status", "paris")
	if err != nil || o.Reason != "NoMatch" || o.Address != "" {
		t.Fatal(o, err)
	}
	delete(edge.Object, "spec")
	if changed, err := a.sync(ctx, edge, nil, now); err != nil || !changed {
		t.Fatal(changed, err)
	}
	if members, _, _ := u.NestedSlice(w.patch.Object, "status", "members"); len(members) != 0 {
		t.Fatal(w.patch)
	}
}
