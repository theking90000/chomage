package network

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"reflect"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/resources"
)

//go:embed crds/*.yaml
var definitions embed.FS

var (
	version       = schema.GroupVersion{Group: "networking.chomage.dev", Version: "v1"}
	networks      = version.WithResource("networks")
	members       = version.WithResource("networkmembers")
	ErrIncomplete = errors.New("need current Network and NetworkMember declarations and topology")
)

type reconciler struct{}

func New() base.Reconciler {
	return compose.Sequential{resources.Definitions(definitions), reconciler{}}
}

type group struct {
	subnet   string
	revision string
	specs    map[string]Member
	objects  map[string]*unstructured.Unstructured
}

// Read the network and every member in its namespace. Include identities
// and declared inputs in the digest, never status or resourceVersion.
func read(ctx context.Context, api dynamic.Interface, id types.NamespacedName) (group, error) {
	g := group{specs: map[string]Member{}, objects: map[string]*unstructured.Unstructured{}}
	if len(validation.IsDNS1123Subdomain(id.Name)) != 0 || len(validation.IsDNS1123Label(id.Namespace)) != 0 {
		return g, ErrIncomplete
	}
	n, err := api.Resource(networks).Namespace(id.Namespace).Get(ctx, id.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return g, ErrIncomplete
	}
	if err != nil {
		return g, err
	}
	if n.GetName() != id.Name || n.GetNamespace() != id.Namespace || n.GetUID() == "" || n.GetDeletionTimestamp() != nil {
		return g, ErrIncomplete
	}
	var ok bool
	g.subnet, ok, err = unstructured.NestedString(n.Object, "spec", "subnet")
	if err != nil || !ok {
		return g, ErrIncomplete
	}
	all, err := api.Resource(members).Namespace(id.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return g, err
	}
	if all.GetContinue() != "" {
		return g, ErrIncomplete
	}
	for i := range all.Items {
		o := &all.Items[i]
		name, found, err := unstructured.NestedString(o.Object, "spec", "network")
		if err != nil || !found {
			return g, ErrIncomplete
		}
		if name != id.Name {
			continue
		}
		raw, ok := o.Object["spec"].(map[string]any)
		var m Member
		if !ok || o.GetNamespace() != id.Namespace || o.GetName() == "" || g.objects[o.GetName()] != nil ||
			o.GetUID() == "" || o.GetResourceVersion() == "" || o.GetDeletionTimestamp() != nil ||
			runtime.DefaultUnstructuredConverter.FromUnstructuredWithValidation(raw, &m, true) != nil {
			return g, ErrIncomplete
		}
		g.specs[o.GetName()], g.objects[o.GetName()] = m, o
	}

	// TODO: not designed. Establish which declarations the authenticated
	// source has finished publishing. A complete API list alone cannot.
	if !inventoryComplete {
		return g, ErrIncomplete
	}

	h := sha256.New()
	enc := json.NewEncoder(h)
	if err := enc.Encode([]any{id, n.GetUID(), g.subnet}); err != nil {
		return g, err
	}
	for _, name := range slices.Sorted(maps.Keys(g.specs)) {
		if err := enc.Encode([]any{name, g.objects[name].GetUID(), g.specs[name]}); err != nil {
			return g, err
		}
	}
	g.revision = fmt.Sprintf("sha256:%x", h.Sum(nil))
	return g, nil
}

// View is one published member's configuration. A caller selecting two
// members must require the same network and revision.
type View struct {
	Subnet netip.Prefix
	Member
	Status
}

// Current only returns a published view that still matches its inputs.
// Rechecking the actual content also detects changes under an old revision.
func Current(ctx context.Context, namespace, name string) (View, error) {
	if len(validation.IsDNS1123Subdomain(name)) != 0 || len(validation.IsDNS1123Label(namespace)) != 0 {
		return View{}, ErrIncomplete
	}
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return View{}, err
	}
	o, err := api.Resource(members).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return View{}, ErrIncomplete
	}
	if err != nil {
		return View{}, err
	}
	n, ok, err := unstructured.NestedString(o.Object, "spec", "network")
	if err != nil || !ok || n == "" {
		return View{}, ErrIncomplete
	}
	g, err := read(ctx, api, types.NamespacedName{Namespace: namespace, Name: n})
	if err != nil {
		return View{}, err
	}
	current := g.objects[name]
	if current == nil || current.GetUID() != o.GetUID() {
		return View{}, ErrIncomplete
	}
	views, err := plan(g.subnet, g.specs)
	if err != nil {
		return View{}, ErrIncomplete
	}
	var status Status
	raw, ok := current.Object["status"].(map[string]any)
	if !ok || runtime.DefaultUnstructuredConverter.FromUnstructuredWithValidation(raw, &status, true) != nil ||
		status.Revision != g.revision || !reflect.DeepEqual(status.Topology, views[name]) {
		return View{}, ErrIncomplete
	}
	// TODO: not designed. Authenticate the exclusive status writer for
	// this member UID and revision through protected Resources evidence.
	if !trustedPublisher {
		return View{}, ErrIncomplete
	}
	return View{Subnet: netip.MustParsePrefix(g.subnet), Member: g.specs[name], Status: status}, nil
}

func (reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return base.Result{}, err
	}
	all, err := api.Resource(networks).List(ctx, metav1.ListOptions{})
	if err != nil {
		return base.Result{}, err
	}
	if all.GetContinue() != "" {
		return base.Result{}, ErrIncomplete
	}
	ids := map[types.NamespacedName]bool{}
	for i := range all.Items {
		n := &all.Items[i]
		ids[types.NamespacedName{Namespace: n.GetNamespace(), Name: n.GetName()}] = true
	}
	// A member can arrive before its network. Report it even when the
	// Network collection is empty, without clearing any previous views.
	declared, err := api.Resource(members).List(ctx, metav1.ListOptions{})
	if err != nil {
		return base.Result{}, err
	}
	if declared.GetContinue() != "" {
		return base.Result{}, ErrIncomplete
	}
	for i := range declared.Items {
		o := &declared.Items[i]
		parent, _, _ := unstructured.NestedString(o.Object, "spec", "network")
		ids[types.NamespacedName{Namespace: o.GetNamespace(), Name: parent}] = true
	}
	var results []base.Result
	var failures []error
	for id := range ids {
		if ctx.Err() != nil {
			return base.Result{}, ctx.Err()
		}
		r, err := reconcile(ctx, api, id)
		if errors.Is(err, ErrIncomplete) {
			r = base.Result{State: base.Unknown, Message: id.String() + ": " + ErrIncomplete.Error()}
		} else if err != nil {
			failures = append(failures, err)
			continue
		}
		results = append(results, r)
	}
	return compose.Merge(results...), errors.Join(append(failures, ctx.Err())...)
}

func reconcile(ctx context.Context, api dynamic.Interface, id types.NamespacedName) (base.Result, error) {
	g, err := read(ctx, api, id)
	if err != nil {
		return base.Result{}, err
	}
	views, err := plan(g.subnet, g.specs)
	if err != nil {
		return base.Result{State: base.Blocked, Message: id.String() + ": " + err.Error()}, nil
	}
	for _, name := range slices.Sorted(maps.Keys(views)) {
		want, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&Status{Revision: g.revision, Topology: views[name]})
		if err != nil {
			return base.Result{}, err
		}
		if reflect.DeepEqual(g.objects[name].Object["status"], want) {
			continue
		}

		fresh, err := read(ctx, api, id)
		if err != nil {
			return base.Result{}, err
		}
		if fresh.revision != g.revision {
			return base.Result{State: base.Pending}, nil
		}
		o := fresh.objects[name]
		if reflect.DeepEqual(o.Object["status"], want) {
			continue
		}
		// TODO: not designed. Verify this identity owns publication of
		// this status and is still authorized for this exact input set.
		if !mayPublish {
			return base.Result{State: base.Blocked, Message: "missing topology publication authority"}, nil
		}
		o.Object["status"] = want
		client := api.Resource(members).Namespace(id.Namespace)
		_, writeErr := client.UpdateStatus(ctx, o, metav1.UpdateOptions{})
		after, err := client.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return base.Result{}, errors.Join(writeErr, err)
		}
		if after.GetUID() != o.GetUID() || after.GetGeneration() != o.GetGeneration() ||
			after.GetDeletionTimestamp() != nil || !reflect.DeepEqual(after.Object["status"], want) {
			if writeErr != nil && !apierrors.IsConflict(writeErr) {
				return base.Result{}, writeErr
			}
			return base.Result{State: base.Unknown, Message: "topology write unconfirmed"}, nil
		}
		return base.Result{State: base.Pending}, nil
	}
	return base.Result{State: base.Converged}, nil
}
