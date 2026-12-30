package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
	"time"

	"github.com/theking90000/chomage/applications/edge/topology"
	"golang.org/x/net/http/httpguts"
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

var errRefNotPermitted = errors.New("HTTPRoute Service reference not permitted")

// Only the target namespace can authorize the reference. Check before
// looking up the Service or its endpoints, so denial reveals neither.
func (r *reconciler) authorizeService(ctx context.Context, source, target string, name gw.ObjectName) error {
	if source == target {
		return nil
	}
	list, err := r.client.Resource(grants).Namespace(target).List(ctx, meta.ListOptions{})
	if err != nil {
		return fmt.Errorf("list ReferenceGrants in %s: %w", target, err)
	}
	for i := range list.Items {
		obj := &list.Items[i]
		if obj.GetDeletionTimestamp() != nil {
			continue
		}
		var grant gw.ReferenceGrant
		if err := convert.FromUnstructured(obj.Object, &grant); err != nil {
			return err
		}
		for _, from := range grant.Spec.From {
			if from.Group != group || from.Kind != "HTTPRoute" || string(from.Namespace) != source {
				continue
			}
			for _, to := range grant.Spec.To {
				if to.Group == "" && to.Kind == "Service" && (to.Name == nil || *to.Name == name) {
					return nil
				}
			}
		}
	}
	return fmt.Errorf("%w: %s/%s", errRefNotPermitted, target, name)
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

// Preflight RE2 syntax and large repetitions before sending a shared
// listener. Envoy applies its own compiled program size limit as well.
func validRegex(pattern string) bool {
	if pattern == "" {
		return false
	}
	re, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return false
	}
	prog, err := syntax.Compile(re.Simplify())
	return err == nil && len(prog.Inst) <= 100
}

func stringMatch(kind, value string) object {
	switch kind {
	case "Exact":
		return object{"exact": value}
	case "RegularExpression":
		if validRegex(value) {
			return object{"safe_regex": object{"regex": value}}
		}
	}
	return nil
}

// Each match is a separate Envoy route. Within a match all conditions
// must hold. Count only the first occurrence of equivalent names.
func (c rule) requestMatch(m gw.HTTPRouteMatch) (rule, bool) {
	c.path = "/"
	if p := m.Path; p != nil {
		c.path = ptr.Deref(p.Value, "/")
		switch ptr.Deref(p.Type, gw.PathMatchPathPrefix) {
		case gw.PathMatchExact:
			c.exact = true
		case gw.PathMatchRegularExpression:
			if !validRegex(c.path) {
				return c, false
			}
			c.regex = true
		case gw.PathMatchPathPrefix:
			if c.path != "/" {
				c.path = strings.TrimSuffix(c.path, "/")
			}
		default:
			return c, false
		}
	}
	if m.Method != nil {
		c.method = true
		switch *m.Method {
		case "GET", "HEAD", "POST", "PUT", "DELETE", "CONNECT", "OPTIONS", "TRACE", "PATCH":
			c.headers = append(c.headers, object{"name": ":method", "string_match": object{"exact": *m.Method}})
		default:
			return c, false
		}
	}
	seen := map[string]bool{}
	for _, h := range m.Headers {
		name := strings.ToLower(string(h.Name))
		if seen[name] {
			continue
		}
		seen[name] = true
		matcher := stringMatch(string(ptr.Deref(h.Type, gw.HeaderMatchExact)), h.Value)
		if !httpguts.ValidHeaderFieldName(name) || matcher == nil {
			return c, false
		}
		if name == "host" {
			name = ":authority"
		}
		c.headers = append(c.headers, object{"name": name, "string_match": matcher})
	}
	clear(seen)
	for _, q := range m.QueryParams {
		name := string(q.Name)
		if seen[name] {
			continue
		}
		seen[name] = true
		matcher := stringMatch(string(ptr.Deref(q.Type, gw.QueryParamMatchExact)), q.Value)
		if matcher == nil {
			return c, false
		}
		c.query = append(c.query, object{"name": name, "string_match": matcher})
	}
	return c, true
}

var gatewayDuration = regexp.MustCompile(`^([0-9]{1,5}(h|m|s|ms)){1,4}$`)

// Ingress makes one upstream attempt. Envoy's route timeout covers the
// complete response, so the shorter enabled deadline bounds that attempt.
func routeTimeout(t *gw.HTTPRouteTimeouts) (string, bool) {
	if t == nil {
		return "0s", true
	}
	parse := func(value *gw.Duration) (time.Duration, bool) {
		if value == nil {
			return 0, true
		}
		if !gatewayDuration.MatchString(string(*value)) {
			return 0, false
		}
		d, err := time.ParseDuration(string(*value))
		return d, err == nil
	}
	request, ok := parse(t.Request)
	backend, valid := parse(t.BackendRequest)
	if !ok || !valid || (request > 0 && backend > request) {
		return "", false
	}
	d := cmp.Or(backend, request)
	if d%time.Second == 0 {
		return fmt.Sprintf("%ds", d/time.Second), true
	}
	return fmt.Sprintf("%d.%03ds", d/time.Second, d.Milliseconds()%1000), true
}

// Reject unsupported constraints before issuing a DNS or certificate request.
// Ignoring even one header or method match could expose a broader route.
func supported(route *gw.HTTPRoute) bool {
	if len(route.Spec.Rules) == 0 {
		return false
	}
	for _, spec := range route.Spec.Rules {
		if _, ok := routeTimeout(spec.Timeouts); !ok || !supportedFilters(spec) || spec.Retry != nil || spec.SessionPersistence != nil {
			return false
		}
		active := len(spec.BackendRefs) == 0 // supportedFilters requires a redirect in this case
		for _, ref := range spec.BackendRefs {
			if ptr.Deref(ref.Group, "") != "" || ptr.Deref(ref.Kind, "Service") != "Service" || (ref.Namespace != nil && *ref.Namespace == "") || ref.Port == nil {
				return false
			}
			active = active || ptr.Deref(ref.Weight, 1) > 0
		}
		if !active {
			return false
		}
		for _, match := range spec.Matches {
			if _, ok := (rule{}).requestMatch(match); !ok {
				return false
			}
		}
	}
	return true
}

func (r *reconciler) rules(ctx context.Context, route *gw.HTTPRoute) ([]rule, error) {
	var rules []rule
	var issue error
	for _, spec := range route.Spec.Rules {
		timeout, ok := routeTimeout(spec.Timeouts)
		if !ok {
			return nil, fmt.Errorf("invalid HTTPRoute timeout")
		}
		entry := rule{filters: spec.Filters, timeout: timeout}
		for _, ref := range spec.BackendRefs {
			weight := ptr.Deref(ref.Weight, 1)
			target := string(ptr.Deref(ref.Namespace, gw.Namespace(route.Namespace)))
			err := r.authorizeService(ctx, route.Namespace, target, ref.Name)
			var b backend
			if err == nil && weight > 0 {
				b, err = r.backend(ctx, target, ref)
			}
			if err != nil {
				if transientAPIError(err) {
					return nil, err
				}
				// Preserve this backend's weight without forwarding it to a healthy peer.
				issue = errors.Join(issue, err)
				b = backend{name: invalidBackend}
			}
			if weight == 0 {
				continue
			}
			b.filters = ref.Filters
			entry.backends = append(entry.backends, b)
			entry.weights = append(entry.weights, weight)
		}
		if len(spec.Matches) == 0 {
			spec.Matches = []gw.HTTPRouteMatch{{}}
		}
		for _, match := range spec.Matches {
			matched, ok := entry.requestMatch(match)
			if !ok {
				return nil, fmt.Errorf("unsupported HTTPRoute match")
			}
			rules = append(rules, matched)
		}
	}
	slices.SortStableFunc(rules, func(a, b rule) int {
		if a.exact != b.exact {
			if a.exact {
				return -1
			}
			return 1
		}
		if order := b.pathPriority() - a.pathPriority(); order != 0 {
			return order
		}
		if a.method != b.method {
			if a.method {
				return -1
			}
			return 1
		}
		return cmp.Or(
			len(b.headers)-len(a.headers), len(b.query)-len(a.query))
	})
	return rules, issue
}

// After exact matches, prefer longer non-root prefixes, then regular
// expressions, then the root fallback. Pattern length has no priority.
func (r rule) pathPriority() int {
	if r.regex {
		return 1
	}
	if r.path == "/" {
		return 0
	}
	return len(r.path)
}
