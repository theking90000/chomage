package main

import (
	"cmp"
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/theking90000/chomage/applications/edge/topology"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	gw "sigs.k8s.io/gateway-api/apis/v1"
)

var convert = runtime.DefaultUnstructuredConverter

type address struct{ node, ip string }

func addresses(edge *u.Unstructured, now time.Time) []address {
	var data struct {
		Spec struct {
			Members []topology.Member `json:"members"`
		} `json:"spec"`
		Status struct {
			Members []topology.Observation `json:"members"`
		} `json:"status"`
	}
	if convert.FromUnstructured(edge.Object, &data) != nil {
		return nil
	}
	var result []address
	for _, o := range data.Status.Members {
		ip, err := netip.ParseAddr(o.Address)
		if err != nil || !ip.IsGlobalUnicast() || ip.Is4In6() || o.Reason != "Resolved" || !o.Fresh(edge.GetGeneration(), now) {
			continue
		}
		for _, m := range data.Spec.Members {
			if m.Machine == o.Machine {
				result = append(result, address{o.Machine, ip.String()})
				break
			}
		}
	}
	return result
}

func (r *reconciler) backend(ctx context.Context, namespace string, ref gw.HTTPBackendRef) (backend, error) {
	name := string(ref.Name)
	svc, err := r.client.Resource(services).Namespace(namespace).Get(ctx, name, meta.GetOptions{})
	if err != nil {
		return backend{}, err
	}
	var service core.Service
	if err = convert.FromUnstructured(svc.Object, &service); err != nil {
		return backend{}, err
	}
	port := slices.IndexFunc(service.Spec.Ports, func(p core.ServicePort) bool { return p.Port == int32(*ref.Port) && p.Protocol == core.ProtocolTCP })
	if port < 0 || service.Spec.Type == core.ServiceTypeExternalName {
		return backend{}, fmt.Errorf("missing TCP Service port %s/%s:%d", namespace, name, *ref.Port)
	}
	list, err := r.client.Resource(endpoints).Namespace(namespace).List(ctx, meta.ListOptions{LabelSelector: discovery.LabelServiceName + "=" + name})
	if err != nil {
		return backend{}, err
	}
	b := backend{name: fmt.Sprintf("%s/%s/%d", namespace, name, *ref.Port)}
	if ptr.Deref(service.Spec.InternalTrafficPolicy, core.ServiceInternalTrafficPolicyCluster) == core.ServiceInternalTrafficPolicyLocal {
		b.local = map[string][]object{}
	}
	slices.SortFunc(list.Items, func(a, b u.Unstructured) int { return cmp.Compare(a.GetName(), b.GetName()) })
	for _, item := range list.Items {
		var slice discovery.EndpointSlice
		if err = convert.FromUnstructured(item.Object, &slice); err != nil {
			return b, err
		}
		for _, p := range slice.Ports {
			if p.Port == nil || ptr.Deref(p.Protocol, core.ProtocolTCP) != core.ProtocolTCP || ptr.Deref(p.Name, "") != service.Spec.Ports[port].Name {
				continue
			}
			for _, ep := range slice.Endpoints {
				if !ptr.Deref(ep.Conditions.Ready, true) || ptr.Deref(ep.Conditions.Terminating, false) {
					continue
				}
				for _, value := range ep.Addresses {
					if ip, err := netip.ParseAddr(value); err == nil && ip.IsGlobalUnicast() {
						target := object{"endpoint": object{"address": socket(ip.String(), *p.Port)}}
						if b.local == nil {
							b.targets = append(b.targets, target)
						} else if ep.NodeName != nil {
							b.local[*ep.NodeName] = append(b.local[*ep.NodeName], target)
						}
					}
				}
			}
		}
	}
	return b, nil
}

// Reject unsupported constraints before issuing a DNS or certificate request.
// Ignoring even one header or method match could expose a broader route.
func supported(route *gw.HTTPRoute) bool {
	if len(route.Spec.Rules) == 0 {
		return false
	}
	for _, spec := range route.Spec.Rules {
		if !supportedFilters(spec) || spec.Timeouts != nil || spec.Retry != nil || spec.SessionPersistence != nil {
			return false
		}
		active := len(spec.BackendRefs) == 0 // supportedFilters requires a redirect in this case
		for _, ref := range spec.BackendRefs {
			if ptr.Deref(ref.Group, "") != "" || ptr.Deref(ref.Kind, "Service") != "Service" || string(ptr.Deref(ref.Namespace, gw.Namespace(route.Namespace))) != route.Namespace || ref.Port == nil {
				return false
			}
			active = active || ptr.Deref(ref.Weight, 1) > 0
		}
		if !active {
			return false
		}
		for _, match := range spec.Matches {
			if match.Method != nil || len(match.Headers)+len(match.QueryParams) > 0 {
				return false
			}
			if match.Path != nil {
				kind := ptr.Deref(match.Path.Type, gw.PathMatchPathPrefix)
				if kind != gw.PathMatchExact && kind != gw.PathMatchPathPrefix {
					return false
				}
			}
		}
	}
	return true
}

func (r *reconciler) rules(ctx context.Context, route *gw.HTTPRoute) ([]rule, error) {
	var rules []rule
	var issue error
	for _, spec := range route.Spec.Rules {
		entry := rule{filters: spec.Filters}
		for _, ref := range spec.BackendRefs {
			weight := ptr.Deref(ref.Weight, 1)
			if weight == 0 {
				continue
			}
			b, err := r.backend(ctx, route.Namespace, ref)
			if err != nil {
				if transientAPIError(err) {
					return nil, err
				}
				// Preserve this backend's weight without forwarding it to a healthy peer.
				issue = err
				b = backend{name: invalidBackend}
			}
			b.filters = ref.Filters
			entry.backends = append(entry.backends, b)
			entry.weights = append(entry.weights, weight)
		}
		if len(spec.Matches) == 0 {
			spec.Matches = []gw.HTTPRouteMatch{{}}
		}
		for _, match := range spec.Matches {
			entry.path = "/"
			entry.exact = false
			if match.Path != nil {
				kind := ptr.Deref(match.Path.Type, gw.PathMatchPathPrefix)
				entry.exact = kind == gw.PathMatchExact
				entry.path = ptr.Deref(match.Path.Value, "/")
				if !entry.exact && entry.path != "/" {
					entry.path = strings.TrimSuffix(entry.path, "/")
				}
			}
			rules = append(rules, entry)
		}
	}
	slices.SortStableFunc(rules, func(a, b rule) int {
		if a.exact != b.exact {
			if a.exact {
				return -1
			}
			return 1
		}
		return len(b.path) - len(a.path)
	})
	return rules, issue
}
