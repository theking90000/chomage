package talosenrollment

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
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

	"github.com/theking90000/chomage/packages/machine"
	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/talos"
)

var enrollments = schema.GroupVersionResource{Group: "talos.chomage.dev", Version: "v1", Resource: "talosenrollments"}

type spec struct {
	Machine       string `json:"machine"`
	Configuration string `json:"configuration"`
	Network       struct {
		Member string `json:"member"`
	} `json:"network"`
}

type revision struct {
	uid     types.UID
	version string
}

type request struct {
	spec
	name                 string
	revision             revision
	conflict             bool
	selection            talos.ConfigurationSpec
	unresolved           string
	missingConfiguration bool
}
type requests []request

func (r request) same(other request) bool {
	return reflect.DeepEqual(r, other)
}

func (rs requests) contains(name string) bool {
	return slices.ContainsFunc(rs, func(r request) bool { return r.name == name })
}

func decode(o *unstructured.Unstructured, resource schema.GroupVersionResource, kind string, into any) (revision, error) {
	raw, ok := o.Object["spec"].(map[string]any)
	if !ok || o.GetAPIVersion() != resource.GroupVersion().String() || o.GetKind() != kind ||
		o.GetNamespace() != "" || o.GetUID() == "" || o.GetResourceVersion() == "" || o.GetName() == "" ||
		runtime.DefaultUnstructuredConverter.FromUnstructuredWithValidation(raw, into, true) != nil {
		return revision{}, unknown("incomplete %s declaration", kind)
	}
	return revision{o.GetUID(), o.GetResourceVersion()}, nil
}

// Collect every claim before using any keys. No ordering can choose a winner.
func inventory(ctx context.Context, api dynamic.Interface) (requests, error) {
	list, err := api.Resource(enrollments).List(ctx, metav1.ListOptions{})
	if err != nil {
		if denied(err) {
			return nil, blocked("access denied")
		}
		return nil, errors.New("cannot read enrollments")
	}
	if list.GetContinue() != "" {
		return nil, unknown("incomplete inventory")
	}
	var out requests
	machines, members := map[string]int{}, map[string]int{}
	for i := range list.Items {
		o := &list.Items[i]
		if o.GetDeletionTimestamp() != nil {
			continue
		}
		r := request{name: o.GetName()}
		r.revision, err = decode(o, enrollments, "TalosEnrollment", &r.spec)
		if err != nil {
			return nil, err
		}
		machines[r.Machine]++
		members[r.Network.Member]++
		out = append(out, r)
	}
	// Classify every claim before deriving routes or an etcd voter set.
	for i := range out {
		r := &out[i]
		r.conflict = machines[r.Machine] > 1 || members[r.Network.Member] > 1
		r.selection, err = talos.LookupConfiguration(ctx, r.Configuration)
		if err != nil {
			r.unresolved = err.Error()
			r.missingConfiguration = errors.Is(err, fs.ErrNotExist)
		}
	}
	return out, ctx.Err()
}

type target struct {
	request
	machineRev   revision
	provisioning *machine.Provisioning
	accessFrom   string
	node, from   network.View
	config       []byte
	ingress      clusterIngress
	retired      string // verified former control-plane address, only for this pass
}

func denied(err error) bool {
	return apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) || errors.Is(err, fs.ErrPermission)
}

func member(ctx context.Context, name string) (network.View, error) {
	view, err := network.Current(ctx, name)
	if denied(err) {
		return network.View{}, blocked("read NetworkMember/%s: access denied", name)
	}
	if err != nil || view.Revision == "" {
		return network.View{}, unknown("no current view for NetworkMember/%s", name)
	}
	return view, nil
}

func readMachine(ctx context.Context, api dynamic.Interface, name string) (machine.Spec, revision, error) {
	var m machine.Spec
	o, err := api.Resource(machine.Machines).Get(ctx, name, metav1.GetOptions{})
	if denied(err) {
		return m, revision{}, blocked("get Machine/%s: access denied", name)
	}
	if apierrors.IsNotFound(err) {
		return m, revision{}, blocked("missing Machine/%s", name)
	}
	if err != nil || o.GetName() != name || o.GetDeletionTimestamp() != nil {
		return m, revision{}, unknown("cannot verify Machine/%s", name)
	}
	rev, err := decode(o, machine.Machines, "Machine", &m)
	return m, rev, err
}

func (all requests) management(ctx context.Context, cluster string) (string, network.View, error) {
	name, err := talos.AccessFrom(ctx, cluster)
	if err != nil {
		return "", network.View{}, blocked("read Cluster/%s: %v", cluster, err)
	}
	for _, r := range all {
		if r.Network.Member == name {
			return "", network.View{}, blocked("Cluster/%s accessFrom NetworkMember/%s is assigned to Machine/%s", cluster, name, r.Machine)
		}
	}
	view, err := member(ctx, name)
	return name, view, err
}

func checkRoute(from, node network.View) error {
	if node.Network != from.Network || node.Address == from.Address || node.PublicKey == from.PublicKey {
		return blocked("require two distinct members of the same network")
	}
	if node.Revision != from.Revision {
		return unknown("network publication changed during lookup")
	}
	if _, err := network.NextHop(from, node); err != nil {
		return unknown("no unique WireGuard route to target")
	}
	return nil
}

func (r request) resolve(ctx context.Context, all requests) (*target, error) {
	if r.conflict {
		return nil, blocked("competing claims on Machine/%s or NetworkMember/%s", r.Machine, r.Network.Member)
	}
	if !r.validReferences() {
		return nil, blocked("invalid resource reference")
	}
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return nil, err
	}
	m, rev, err := readMachine(ctx, api, r.Machine)
	if err != nil {
		return nil, err
	}
	node, err := member(ctx, r.Network.Member)
	if err != nil {
		return nil, err
	}
	if r.unresolved != "" {
		return nil, blocked("read TalosConfiguration/%s: %s", r.Configuration, r.unresolved)
	}
	local := r.selection
	source, from, err := all.management(ctx, local.Cluster)
	if err != nil {
		return nil, err
	}
	if err := checkRoute(from, node); err != nil {
		return nil, err
	}
	ingress, err := all.peers(ctx, api, r.Network.Member, node, local)
	if err != nil {
		return nil, err
	}
	data, err := talos.Current(ctx, r.Configuration)
	if err != nil {
		return nil, blocked("read TalosConfiguration/%s: %v", r.Configuration, err)
	}
	if local.Etcd != "" || local.Kubernetes != "" {
		defer clear(data)
		data, err = bindComponents(data, local, node, ingress.servers)
		if err != nil {
			return nil, err
		}
	}
	return &target{request: r, machineRev: rev, provisioning: m.Provisioning, node: node, accessFrom: source, from: from, config: data, ingress: ingress}, nil
}

func (r request) validReferences() bool {
	for _, name := range []string{r.Machine, r.Configuration, r.Network.Member} {
		if len(validation.IsDNS1123Subdomain(name)) != 0 {
			return false
		}
	}
	return true
}

// Check the whole set of claims again. A new competing enrollment need
// not change the existing enrollment's resource version.
func (t *target) recheck(ctx context.Context) error {
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return err
	}
	all, err := inventory(ctx, api)
	if err != nil {
		return err
	}
	for _, r := range all {
		if !r.same(t.request) {
			continue
		}
		current, err := r.resolve(ctx, all)
		if err != nil {
			return err
		}
		defer clear(current.config)
		if current.machineRev != t.machineRev || current.accessFrom != t.accessFrom || !reflect.DeepEqual(current.node, t.node) ||
			!reflect.DeepEqual(current.from, t.from) || !reflect.DeepEqual(current.ingress, t.ingress) || !bytes.Equal(current.config, t.config) {
			return unknown("installation inputs changed during observation")
		}
		key, err := privateKey(ctx, t.from)
		clear(key)
		if err != nil {
			return err
		}
		return ctx.Err()
	}
	return unknown("enrollment changed, withdrawn or in conflict")
}
