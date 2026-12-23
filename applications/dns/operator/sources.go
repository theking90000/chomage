package main

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/applications/dns/operator/evidence"
	"github.com/theking90000/chomage/applications/dns/operator/plan"
)

const sourceAnnotation = "dns.chomage.dev/source"

var endpointResource = schema.GroupVersionResource{Group: "externaldns.k8s.io", Version: "v1alpha1", Resource: "dnsendpoints"}
var errSource = errors.New("DNS source inventory incomplete, changed or unverified")

// Keep the full identity and membership together even while the endpoint list
// is empty. A digest-derived name alone cannot establish ownership.
type membership struct {
	Zone     evidence.Zone `json:"zone"`
	Key      plan.Key      `json:"key"`
	Active   []plan.Member `json:"active"`
	Retiring []plan.Member `json:"retiring"`
}

func (m membership) endpoint() (*unstructured.Unstructured, error) {
	z, k := m.Zone, m.Key
	if k.ZoneUID == "" || len(m.Active)+len(m.Retiring) == 0 {
		return nil, errSource
	}
	values := make([]string, 0, len(m.Active))
	for i, r := range slices.Concat(m.Active, m.Retiring) {
		answer, err := evidence.CanonicalTargets(k.Type, []string{r.Value})
		if err != nil || answer[0] != r.Value || r.UID == "" || r.Generation < 1 || len(validation.IsDNS1035Label(r.Name)) > 0 {
			return nil, errSource
		}
		if i < len(m.Active) {
			if i > 0 && m.Active[i-1].UID >= r.UID {
				return nil, errSource
			}
			values = append(values, r.Value)
		}
	}
	sets, err := z.Index([]evidence.Set{{Domain: k.Domain, Type: k.Type, Targets: values}})
	if err != nil {
		return nil, errSource
	}
	name := z.ChildName(k.Domain, k.Type)
	endpoints := []any{}
	if len(values) > 0 {
		// Each canonical RDATA string is one target, including all segments
		// of a TXT answer and all four fields of an SRV answer.
		targets := []any{}
		for _, v := range sets[name].Targets {
			targets = append(targets, v)
		}
		endpoints = append(endpoints, map[string]any{"dnsName": k.Domain, "recordType": k.Type, "targets": targets})
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return nil, errSource
	}
	obj := &unstructured.Unstructured{}
	obj.SetAPIVersion(endpointResource.GroupVersion().String())
	obj.SetKind("DNSEndpoint")
	obj.SetName(name)
	obj.SetNamespace(z.Namespace())
	obj.SetAnnotations(map[string]string{sourceAnnotation: string(raw)})
	obj.Object["spec"] = map[string]any{"endpoints": endpoints}
	return obj, nil
}

func decodeSource(obj *unstructured.Unstructured, z evidence.Zone, zoneUID string) (plan.Key, plan.Source, error) {
	var m membership
	var s plan.Source
	if obj == nil || obj.GetUID() == "" || obj.GetResourceVersion() == "" || obj.GetDeletionTimestamp() != nil ||
		len(obj.GetOwnerReferences()) != 0 || len(obj.GetFinalizers()) != 0 ||
		json.Unmarshal([]byte(obj.GetAnnotations()[sourceAnnotation]), &m) != nil || m.Zone != z || m.Key.ZoneUID != zoneUID {
		return plan.Key{}, s, errSource
	}
	want, err := m.endpoint()
	if err != nil || obj.GroupVersionKind() != want.GroupVersionKind() || obj.GetName() != want.GetName() || obj.GetNamespace() != want.GetNamespace() ||
		obj.GetAnnotations()[sourceAnnotation] != want.GetAnnotations()[sourceAnnotation] || !reflect.DeepEqual(obj.Object["spec"], want.Object["spec"]) {
		return plan.Key{}, s, errSource
	}
	s = plan.Source{Namespace: obj.GetNamespace(), Name: obj.GetName(), UID: string(obj.GetUID()), Version: obj.GetResourceVersion(), Active: m.Active, Retiring: m.Retiring}
	return m.Key, s, nil
}

func listSources(ctx context.Context, c dynamic.Interface, z evidence.Zone, zoneUID string) (map[plan.Key]plan.Source, error) {
	if z.Validate() != nil || zoneUID == "" {
		return nil, errSource
	}
	page, err := c.Resource(endpointResource).Namespace(z.Namespace()).List(ctx, metav1.ListOptions{})
	if err != nil || page.GetAPIVersion() != endpointResource.GroupVersion().String() || page.GetKind() != "DNSEndpointList" ||
		page.GetResourceVersion() == "" || page.GetContinue() != "" || page.GetRemainingItemCount() != nil && *page.GetRemainingItemCount() != 0 {
		return nil, errSource
	}
	sources := make(map[plan.Key]plan.Source, len(page.Items))
	seen := map[string]bool{}
	for i := range page.Items {
		key, s, err := decodeSource(&page.Items[i], z, zoneUID)
		if err != nil || seen[s.UID] || sources[key].UID != "" {
			return nil, errSource
		}
		sources[key], seen[s.UID] = s, true
	}
	return sources, nil
}

// The caller rechecks contributors, binding and provider evidence. Test the
// child again here, then change membership and spec in one conditional write.
func applySource(ctx context.Context, c dynamic.Interface, z evidence.Zone, d plan.Difference) error {
	if z.Validate() != nil {
		return errSource
	}
	client := c.Resource(endpointResource).Namespace(z.Namespace())
	name := z.ChildName(d.Key.Domain, d.Key.Type)
	if d.Action != "Create" {
		if d.UID == "" || d.Version == "" {
			return errSource
		}
		old, err := client.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return errSource
		}
		k, s, err := decodeSource(old, z, d.Key.ZoneUID)
		if err != nil || k != d.Key || s.UID != d.UID || s.Version != d.Version {
			return errSource
		}
		switch d.Action {
		case "Delete":
			if len(s.Active) != 0 {
				return errSource
			}
			uid := old.GetUID()
			if client.Delete(ctx, name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &d.Version}}) != nil {
				return errSource
			}
			return nil
		case "Acknowledge":
			if !slices.Equal(s.Active, d.Active) || len(s.Retiring) == 0 || len(d.Retiring) != 0 {
				return errSource
			}
		case "Replace":
			if slices.Equal(s.Active, d.Active) {
				return errSource
			}
		default:
			return errSource
		}
	} else if d.UID != "" || d.Version != "" || len(d.Active) == 0 || len(d.Retiring) > 0 {
		return errSource
	}

	desired, err := (membership{Zone: z, Key: d.Key, Active: d.Active, Retiring: d.Retiring}).endpoint()
	if err != nil {
		return errSource
	}
	var saved *unstructured.Unstructured
	if d.Action == "Create" {
		saved, err = client.Create(ctx, desired, metav1.CreateOptions{})
	} else {
		patch, _ := json.Marshal([]map[string]any{
			{"op": "test", "path": "/metadata/uid", "value": d.UID},
			{"op": "test", "path": "/metadata/resourceVersion", "value": d.Version},
			{"op": "replace", "path": "/metadata/annotations/dns.chomage.dev~1source", "value": desired.GetAnnotations()[sourceAnnotation]},
			{"op": "replace", "path": "/spec", "value": desired.Object["spec"]},
		})
		saved, err = client.Patch(ctx, name, types.JSONPatchType, patch, metav1.PatchOptions{})
	}
	if err != nil {
		return errSource
	}
	key, s, err := decodeSource(saved, z, d.Key.ZoneUID)
	if err != nil || key != d.Key || d.UID != "" && s.UID != d.UID || !slices.Equal(s.Active, d.Active) || !slices.Equal(s.Retiring, d.Retiring) {
		return errSource
	}
	return nil
}

// Retain the namespace across withdrawal. Never adopt a namespace solely
// because it has the expected name.
var namespaces = schema.GroupVersionResource{Version: "v1", Resource: "namespaces"}
var errNamespace = errors.New("source namespace absent")

const ownerAnnotation = "dns.chomage.dev/owner"

func sourceNamespace(ctx context.Context, c dynamic.Interface, z evidence.Zone) (string, error) {
	ns, err := c.Resource(namespaces).Get(ctx, z.Namespace(), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return "", errNamespace
	}
	if err != nil || ns.GetName() != z.Namespace() || ns.GetUID() == "" || ns.GetDeletionTimestamp() != nil || ns.GetAnnotations()[ownerAnnotation] != z.OwnerID() {
		return "", errSource
	}
	return string(ns.GetUID()), nil
}

func createNamespace(ctx context.Context, c dynamic.Interface, z evidence.Zone) error {
	ns := &unstructured.Unstructured{}
	ns.SetAPIVersion("v1")
	ns.SetKind("Namespace")
	ns.SetName(z.Namespace())
	ns.SetAnnotations(map[string]string{ownerAnnotation: z.OwnerID()})
	if _, err := c.Resource(namespaces).Create(ctx, ns, metav1.CreateOptions{}); err != nil {
		return errSource
	}
	return nil
}
