package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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

type serviceRef struct {
	kind           gw.Kind
	source, target string
	name           gw.ObjectName
}

var errRefNotPermitted = errors.New("route Service reference not permitted")

// Only the target namespace can authorize the reference. Check before
// looking up the Service or its endpoints, so denial reveals neither.
func (p *pass) authorizeService(ref serviceRef) error {
	if ref.source == ref.target {
		return nil
	}
	idx := p.referenceGrants()
	if idx.err != nil {
		return idx.err
	}
	if idx.services[ref] || idx.services[serviceRef{kind: ref.kind, source: ref.source, target: ref.target}] {
		return nil
	}
	return fmt.Errorf("%w: %s/%s", errRefNotPermitted, ref.target, ref.name)
}

func (r *reconciler) backend(ctx context.Context, namespace string, ref gw.BackendRef, protocol core.Protocol) (backend, error) {
	name := string(ref.Name)
	svc, err := r.client.Resource(services).Namespace(namespace).Get(ctx, name, meta.GetOptions{})
	if err != nil {
		return backend{}, err
	}
	var service core.Service
	if err = convert.FromUnstructured(svc.Object, &service); err != nil {
		return backend{}, err
	}
	port := slices.IndexFunc(service.Spec.Ports, func(p core.ServicePort) bool { return p.Port == int32(*ref.Port) && p.Protocol == protocol })
	if port < 0 || service.Spec.Type == core.ServiceTypeExternalName {
		return backend{}, fmt.Errorf("missing %s Service port %s/%s:%d", protocol, namespace, name, *ref.Port)
	}
	list, err := r.client.Resource(endpoints).Namespace(namespace).List(ctx, meta.ListOptions{LabelSelector: discovery.LabelServiceName + "=" + name})
	if err != nil {
		return backend{}, err
	}
	b := backend{name: fmt.Sprintf("%s/%s/%d", namespace, name, *ref.Port)}
	if protocol == core.ProtocolUDP {
		b.name += "/udp"
	}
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
			if p.Port == nil || ptr.Deref(p.Protocol, core.ProtocolTCP) != protocol || ptr.Deref(p.Name, "") != service.Spec.Ports[port].Name {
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

// RE2 compiles UTF-8 bytes, while Go counts a whole rune class as one
// instruction. Emit the normalized expression we budget, so parser-specific
// escapes, Unicode tables and redundant alternatives cannot change its size.
func envoyRegex(pattern string) (string, bool) {
	if pattern == "" {
		return "", false
	}
	re, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return "", false
	}
	// Reserve space for RE2's unanchored search and match instructions.
	budget := 100 - 8
	re = re.Simplify()
	if !regexFits(re, &budget) {
		return "", false
	}
	return re.String(), true
}

// Charge each UTF-8 byte or ASCII range plus branching overhead. A full
// non-ASCII tail (as in [^/]) uses RE2's shared UTF-8 suffixes. Reject
// arbitrary Unicode ranges whose expansion depends on the RE2 compiler.
func regexFits(re *syntax.Regexp, budget *int) bool {
	switch re.Op {
	case syntax.OpLiteral:
		for _, r := range re.Rune {
			if re.Flags&syntax.FoldCase != 0 {
				// Include every case variant, including multi-byte folds.
				for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
					*budget -= 2 * utf8.RuneLen(f)
				}
			}
			*budget -= 2 * utf8.RuneLen(r)
		}
	case syntax.OpCharClass:
		for i := 0; i < len(re.Rune); i += 2 {
			lo, hi := re.Rune[i], re.Rune[i+1]
			if hi >= utf8.RuneSelf {
				if lo > utf8.RuneSelf || hi != unicode.MaxRune {
					return false
				}
				*budget -= 32
			}
			*budget -= 2
		}
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		*budget -= 32
	case syntax.OpConcat:
	case syntax.OpAlternate:
		*budget -= 2 * (len(re.Sub) - 1)
	default:
		*budget -= 4
	}
	if *budget < 0 {
		return false
	}
	for _, sub := range re.Sub {
		if !regexFits(sub, budget) {
			return false
		}
	}
	return true
}

func stringMatch(kind, value string) object {
	switch kind {
	case "Exact":
		return object{"exact": value}
	case "RegularExpression":
		if value, ok := envoyRegex(value); ok {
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
			pattern, ok := envoyRegex(c.path)
			if !ok {
				return c, false
			}
			c.path, c.regex = pattern, true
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
		case "GET", "HEAD", "POST", "PUT", "DELETE", "OPTIONS", "TRACE", "PATCH":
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

// requestMatch has already normalized paths, header names and defaults,
// including the method as a :method header. JSON orders map keys so the
// order of equivalent header and query constraints does not affect identity.
func (r rule) matchKey() (string, error) {
	byName := func(conditions []object) object {
		result := object{}
		for _, c := range conditions {
			result[c["name"].(string)] = c["string_match"]
		}
		return result
	}
	key, err := json.Marshal([]any{r.path, r.exact, r.regex, byName(r.headers), byName(r.query)})
	return string(key), err
}

var gatewayDuration = regexp.MustCompile(`^([0-9]{1,5}(h|m|s|ms)){1,4}$`)

func routeTimeouts(t *gw.HTTPRouteTimeouts) (time.Duration, time.Duration, bool) {
	if t == nil {
		return 0, 0, true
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
	return request, backend, ok && valid && (request == 0 || backend <= request)
}

// Reject unsupported constraints before issuing a DNS or certificate request.
// Ignoring even one header or method match could expose a broader route.
func supported(route *gw.HTTPRoute) bool {
	if len(route.Spec.Rules) == 0 {
		return false
	}
	for _, spec := range route.Spec.Rules {
		if _, _, ok := routeTimeouts(spec.Timeouts); !ok || !supportedFilters(spec) || spec.Retry != nil || spec.SessionPersistence != nil {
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

func (p *pass) rules(route *gw.HTTPRoute) ([]rule, error) {
	var rules []rule
	var issue error
	for _, spec := range route.Spec.Rules {
		timeout, backendTimeout, ok := routeTimeouts(spec.Timeouts)
		if !ok {
			return nil, fmt.Errorf("invalid HTTPRoute timeout")
		}
		entry := rule{filters: spec.Filters, timeout: timeout, backendTimeout: backendTimeout}
		for _, ref := range spec.BackendRefs {
			weight := ptr.Deref(ref.Weight, 1)
			target := string(ptr.Deref(ref.Namespace, gw.Namespace(route.Namespace)))
			key := serviceRef{"HTTPRoute", route.Namespace, target, ref.Name}
			err := p.authorizeService(key)
			var b backend
			if err == nil && weight > 0 {
				b, err = p.backend(p, target, ref.BackendRef, core.ProtocolTCP)
				if err == nil && target != route.Namespace {
					b.grant = &key
				}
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
	sortRules(rules)
	return rules, issue
}

// Preserve route creation order, namespace/name and declaration order on ties.
func sortRules(rules []rule) {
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
