package network

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
)

var (
	version       = schema.GroupVersion{Group: "networking.chomage.dev", Version: "v1"}
	networks      = version.WithResource("networks")
	members       = version.WithResource("networkmembers")
	ErrIncomplete = errors.New("need complete, current Network and NetworkMember evidence")
)

type group struct {
	network *unstructured.Unstructured
	members map[string]*unstructured.Unstructured
}

// Include empty networks and orphaned members. Neither collection alone
// identifies every network that needs attention.
func observe(ctx context.Context, api dynamic.Interface, namespace string) (map[types.NamespacedName]*group, error) {
	nets, err := api.Resource(networks).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	all, err := api.Resource(members).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	if nets.GetContinue() != "" || all.GetContinue() != "" {
		return nil, ErrIncomplete
	}

	groups := map[types.NamespacedName]*group{}
	for i := range nets.Items {
		n := &nets.Items[i]
		id := types.NamespacedName{Namespace: n.GetNamespace(), Name: n.GetName()}
		if id.Namespace == "" || id.Name == "" || groups[id] != nil || namespace != "" && namespace != id.Namespace {
			return nil, ErrIncomplete
		}
		groups[id] = &group{network: n, members: map[string]*unstructured.Unstructured{}}
	}
	for i := range all.Items {
		m := &all.Items[i]
		parent, ok, err := unstructured.NestedString(m.Object, "spec", "network")
		if err != nil || !ok || parent == "" || m.GetNamespace() == "" || m.GetName() == "" {
			return nil, ErrIncomplete
		}
		id := types.NamespacedName{Namespace: m.GetNamespace(), Name: parent}
		if groups[id] == nil {
			groups[id] = &group{members: map[string]*unstructured.Unstructured{}}
		}
		if groups[id].members[m.GetName()] != nil || namespace != "" && namespace != id.Namespace {
			return nil, ErrIncomplete
		}
		groups[id].members[m.GetName()] = m
	}
	return groups, nil
}

// The revision identifies the declarations read together. It changes on
// recreation or a spec edit, never on a status write.
func (g *group) revision() (string, error) {
	if g == nil || g.network == nil {
		return "", ErrIncomplete
	}
	h := sha256.New()
	enc := json.NewEncoder(h)
	add := func(o *unstructured.Unstructured) error {
		if o.GetUID() == "" || o.GetResourceVersion() == "" || o.GetDeletionTimestamp() != nil {
			return ErrIncomplete
		}
		return enc.Encode([]any{o.GetNamespace(), o.GetName(), o.GetUID(), o.Object["spec"]})
	}
	if err := add(g.network); err != nil {
		return "", err
	}
	for _, name := range slices.Sorted(maps.Keys(g.members)) {
		if err := add(g.members[name]); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("sha256:%x", h.Sum(nil)), nil
}

func (g *group) plan() (routing, error) {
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
		specs[name] = m
	}
	return plan(subnet, specs)
}

func statusMatches(s Status, o *unstructured.Unstructured) bool {
	raw, ok := o.Object["status"].(map[string]any)
	var got Status
	return ok && runtime.DefaultUnstructuredConverter.FromUnstructuredWithValidation(raw, &got, true) == nil &&
		reflect.DeepEqual(got, s)
}

// Use the observed resourceVersion for the conditional status update.
// A lost response is resolved by reading the same member back.
func updateStatus(ctx context.Context, api dynamic.Interface, o *unstructured.Unstructured, s Status) error {
	data, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&s)
	if err != nil {
		return err
	}
	client := api.Resource(members).Namespace(o.GetNamespace())
	next := o.DeepCopy()
	next.Object["status"] = data
	_, writeErr := client.UpdateStatus(ctx, next, metav1.UpdateOptions{})
	after, err := client.Get(ctx, o.GetName(), metav1.GetOptions{})
	if err != nil {
		return errors.Join(writeErr, err)
	}
	if after.GetUID() != o.GetUID() || after.GetGeneration() != o.GetGeneration() ||
		after.GetDeletionTimestamp() != nil || !statusMatches(s, after) {
		if writeErr != nil && !apierrors.IsConflict(writeErr) {
			return writeErr
		}
		return ErrIncomplete
	}
	return nil
}
