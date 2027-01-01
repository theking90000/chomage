package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"maps"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/theking90000/chomage/base"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/utils/ptr"
	gw "sigs.k8s.io/gateway-api/apis/v1"
)

type attachment struct {
	resource                                   schema.GroupVersionResource
	item                                       *u.Unstructured
	route                                      gw.HTTPRoute
	parent                                     object
	port                                       int32
	pending                                    string
	rules                                      []rule
	contributes                                bool
	edge                                       string
	rejected, backendIssue, dnsIssue, tlsIssue string
}

func (a *attachment) report(p *pass) (string, error) {
	var issues []string
	parents, _, _ := u.NestedSlice(a.item.Object, "status", "parents")
	var old, keep []any
	for _, raw := range parents {
		parent := raw.(object)
		if parent["controllerName"] != controllerName {
			keep = append(keep, parent)
			continue
		}
		old, _, _ = u.NestedSlice(parent, "conditions")
	}
	if a.parent != nil {
		var list []any
		for _, c := range []struct{ kind, success, issue string }{
			{"Accepted", "Accepted", a.rejected}, {"ResolvedRefs", "ResolvedRefs", a.backendIssue},
			{"Programmed", "Programmed", a.pending},
			{"DNSReady", "Ready", a.dnsIssue}, {"TLSReady", "Ready", a.tlsIssue},
		} {
			if a.resource != routes && (c.kind == "TLSReady" || c.kind == "DNSReady" && a.resource != tlsRoutes) {
				continue
			}
			if c.issue != "" {
				issues = append(issues, c.kind+"="+c.issue)
			}
			list = append(list, conditions(a.item, old, c.kind, cmp.Or(c.issue, c.success), c.issue == ""))
			if a.rejected != "" {
				break
			}
		}
		keep = append(keep, object{"parentRef": a.parent, "controllerName": controllerName, "conditions": list})
	}
	if len(keep) == len(parents) && a.parent == nil {
		return "", nil
	}
	if keep == nil {
		keep = []any{}
	}
	return strings.Join(issues, ", "), p.status(a.resource, a.item, object{"parents": keep})
}

func (p *pass) ordered(resource schema.GroupVersionResource) ([]u.Unstructured, error) {
	list, err := p.api(resource).List(p, meta.ListOptions{})
	// Upgrades may install route CRDs independently. A failed read of an
	// existing API must still abort the pass before snapshots are replaced.
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// This is also the tie-break order for equally specific matches.
	slices.SortFunc(list.Items, func(a, b u.Unstructured) int {
		return cmp.Or(a.GetCreationTimestamp().Time.Compare(b.GetCreationTimestamp().Time), cmp.Compare(a.GetNamespace()+"/"+a.GetName(), b.GetNamespace()+"/"+b.GetName()))
	})
	return list.Items, nil
}

func (a *attachment) selectEdge(refs []gw.ParentReference) error {
	for _, ref := range refs {
		if ptr.Deref(ref.Group, "") != "edge.chomage.dev" || ptr.Deref(ref.Kind, "") != "Edge" {
			continue
		}
		a.edge = string(ref.Name)
		a.port = int32(ptr.Deref(ref.Port, 0))
		if len(refs) != 1 || ref.SectionName != nil || ref.Namespace != nil {
			a.rejected = "UnsupportedValue"
		}
		var err error
		a.parent, err = convert.ToUnstructured(&ref)
		return err
	}
	return nil
}

func (p *pass) attachments() ([]*attachment, error) {
	items, err := p.ordered(routes)
	if err != nil {
		return nil, err
	}
	var result []*attachment
	for i := range items {
		a := &attachment{item: &items[i], resource: routes}
		if err := convert.FromUnstructured(a.item.Object, &a.route); err != nil {
			return nil, err
		}
		result = append(result, a)
		refs := a.route.Spec.ParentRefs
		if len(refs) == 1 && ptr.Deref(refs[0].Namespace, "") == ns &&
			ptr.Deref(refs[0].Group, group) == group && ptr.Deref(refs[0].Kind, "Gateway") == "Gateway" {
			slog.WarnContext(p, "Ignoring HTTPRoute with legacy Gateway parent. Use group edge.chomage.dev and kind Edge without a parent namespace",
				"namespace", a.item.GetNamespace(), "name", a.item.GetName(), "gateway", refs[0].Name)
		}
		if err := a.selectEdge(refs); err != nil {
			return nil, err
		}
		if a.parent == nil || a.rejected != "" {
			continue
		}
		a.port = cmp.Or(a.port, 80)
		if reservedTCP(a.port) || a.port == 443 || len(a.route.Spec.Hostnames) == 0 || !supported(&a.route) {
			a.rejected = "UnsupportedValue"
		}
		for _, key := range []string{"ingress.chomage.dev/dns", "ingress.chomage.dev/https"} {
			if v, ok := a.route.Annotations[key]; ok && v != "true" && v != "false" {
				a.rejected = "UnsupportedValue"
			}
		}
	}
	return result, nil
}

// Talos enrollment and the kubelet own these host ports.
func reservedTCP(port int32) bool {
	switch port {
	case 2379, 2380, 6443, 10250, 50000, 50001:
		return true
	}
	return port < 1 || port > 65535
}

func (a *attachment) https() bool { return a.route.Annotations["ingress.chomage.dev/https"] != "false" }
func (a *attachment) dns() bool {
	if a.resource == tlsRoutes {
		return a.item.GetAnnotations()["ingress.chomage.dev/dns"] != "false"
	}
	return a.route.Annotations["ingress.chomage.dev/dns"] != "false"
}

func (a *attachment) sharesDNS(other *attachment) bool {
	return a.edge == other.edge && a.dns() == other.dns()
}

// The first accepted route sets the Edge and publication policy for a hostname.
// Admit all names of a route together so a rejected route reserves nothing.
func groupHosts(attachments []*attachment) map[string][]*attachment {
	groups := map[string][]*attachment{}

	for _, a := range attachments {
		if a.parent == nil || a.rejected != "" {
			continue
		}
		seen := map[gw.Hostname]bool{}

		for _, host := range a.route.Spec.Hostnames {
			if seen[host] {
				a.rejected = "HostnameConflict"
				break
			}
			seen[host] = true
			if a.https() && len(host) > 239 {
				a.rejected = "UnsupportedValue"
				break
			}
			if members := groups[string(host)]; len(members) > 0 {
				first := members[0]
				if !first.sharesDNS(a) || first.port != a.port || first.https() != a.https() {
					a.rejected = "HostnameConflict"
					break
				}
			}
		}
		if a.rejected != "" {
			continue
		}
		for _, host := range a.route.Spec.Hostnames {
			groups[string(host)] = append(groups[string(host)], a)
		}
	}
	return groups
}

// Retry incomplete observations before publishing or pruning. Missing
// objects and denied access still follow the normal withdrawal path.
func transientAPIError(err error) bool {
	var network net.Error
	return apierrors.IsConflict(err) || apierrors.IsServiceUnavailable(err) ||
		apierrors.IsTooManyRequests(err) || apierrors.IsInternalError(err) ||
		apierrors.IsTimeout(err) || apierrors.IsServerTimeout(err) || errors.As(err, &network)
}

func (p *pass) resolveRules(a *attachment) error {
	rules, err := p.rules(&a.route)
	if err != nil {
		if transientAPIError(err) {
			return err
		}
		log.Printf("HTTPRoute %s/%s: %v", a.route.Namespace, a.route.Name, err)
		a.backendIssue = "BackendUnavailable"
		if errors.Is(err, errRefNotPermitted) {
			a.backendIssue = "RefNotPermitted"
		}
	}
	a.rules = rules
	return nil
}

// Publish only if at least one selected rule has a usable reference.
// An HTTP redirect is self-contained and has no backend.
func (p *pass) publishDNS(host, edge string, rules []rule) string {
	if !slices.ContainsFunc(rules, func(r rule) bool {
		return len(r.backends) == 0 || slices.ContainsFunc(r.backends, func(b backend) bool { return b.name != invalidBackend })
	}) {
		return "BackendUnavailable"
	}
	binding, err := p.ensure(bindings, "DNSBinding", hostnameID(host), object{"name": host, "edge": edge})
	if err != nil {
		if transientAPIError(err) {
			p.retry = errors.Join(p.retry, err)
		}
		log.Printf("DNSBinding for %s: %v", host, err)
		return "DNSUnavailable"
	}
	if !current(binding, "Published") {
		return "PublicationPending"
	}
	return ""
}

// Resolve DNS and TLS once per hostname. Service access and backend errors
// stay with the HTTPRoute that declared each rule.
func (p *pass) resolveHost(host string, members []*attachment) (site, error) {
	first := members[0]
	s := site{port: first.port, host: host, tls: first.https()}
	if len(members) == 1 {
		s.rules = first.rules
		first.contributes = true
	} else {
		// Members are in declaration priority order. Compare request matches
		// before sorting by specificity and independently of backend health.
		seen := map[string]bool{}
		for _, a := range members {
			for _, r := range a.rules {
				key, err := r.matchKey()
				if err != nil {
					return site{}, err
				}
				if seen[key] {
					continue
				}
				seen[key] = true
				a.contributes = true
				s.rules = append(s.rules, r)
			}
		}
		sortRules(s.rules)
	}
	var dnsIssue, tlsIssue string
	if first.dns() {
		dnsIssue = p.publishDNS(host, first.edge, s.rules)
	}
	if s.tls {
		if err := p.certificate(&s); err != nil {
			if transientAPIError(err) {
				return site{}, err
			}
			log.Print(err)
			tlsIssue = "CertificateUnavailable"
			if errors.Is(err, errAmbiguous) {
				tlsIssue = "AmbiguousCertificate"
			}
		}
	}
	for _, a := range members {
		a.dnsIssue = cmp.Or(a.dnsIssue, dnsIssue)
		a.tlsIssue = cmp.Or(a.tlsIssue, tlsIssue)
	}
	return s, nil
}

func (r *reconciler) newPass(ctx context.Context) *pass {
	return &pass{reconciler: r, Context: ctx, wanted: map[schema.GroupVersionResource]map[string]bool{}}
}

func (r *reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	p := r.newPass(ctx)
	// Withdraw revoked access before unrelated API calls can block publication.
	revokeErr := p.revokeServices()
	result, err := p.run()
	if err := errors.Join(revokeErr, err, p.retry); err != nil {
		return base.Result{}, err
	}
	if p.changed {
		return base.Result{State: base.Pending}, nil
	}
	return result, nil
}

// Keep placement unchanged. Recheck only previously allowed
// references, without opening new listeners or resolving new endpoints.
func (p *pass) revokeServices() error {
	refs := map[serviceRef][]*backend{}
	for _, m := range p.previous {
		for _, sites := range m {
			for _, s := range sites {
				for _, rule := range s.rules {
					for i := range rule.backends {
						b := &rule.backends[i]
						if b.grant != nil {
							refs[*b.grant] = append(refs[*b.grant], b)
						}
					}
				}
			}
		}
	}
	var retry error
	changed := false
	for ref, backends := range refs {
		err := p.authorizeService(ref)
		if err == nil {
			continue
		}
		if transientAPIError(err) {
			retry = errors.Join(retry, err)
			continue
		}
		changed = true
		log.Printf("withdraw Service reference from %s: %v", ref.source, err)
		for _, b := range backends {
			*b = backend{name: invalidBackend, filters: b.filters}
		}
	}
	// An interrupted notification needs another attempt even after the
	// revoked reference has been removed from the cached machine.
	nodes := p.pending
	if changed {
		nodes = p.previous
	}
	return errors.Join(retry, p.publishMachines(p, nodes))
}

func (p *pass) run() (base.Result, error) {
	blocked := base.Result{State: base.Blocked}
	role, err := p.api(roles).Get(p, "chomage-ingress", meta.GetOptions{})
	if err != nil {
		return blocked, err
	}
	if role.GetDeletionTimestamp() != nil {
		return blocked, fmt.Errorf("ingress role is terminating")
	}
	p.role = role
	// Disabling automation withdraws all our rules, even if Edge is offline.
	if len(p.firewallSources) == 0 {
		p.retry = p.prune(firewallRules)
	} else {
		p.retry = p.narrowFirewall()
	}
	list, err := p.api(edges).List(p, meta.ListOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return base.Result{State: base.Blocked, Message: "waiting for the Edge API"}, nil
		}
		return blocked, fmt.Errorf("list edges.edge.chomage.dev/v1: %w", err)
	}
	topology := map[string][]address{}
	for i := range list.Items {
		edge := &list.Items[i]
		if edge.GetDeletionTimestamp() == nil {
			topology[edge.GetName()] = addresses(edge, time.Now())
		}
	}
	attachments, err := p.attachments()
	if err != nil {
		return blocked, err
	}
	p.tlsIndex = p.discoverCertificates()
	// Decide claims from declarations before checking runtime availability.
	// An outage must never promote an incompatible route on another Edge.
	groups := groupHosts(attachments)
	for _, a := range attachments {
		if a.parent == nil || a.rejected != "" {
			continue
		}
		if _, ok := topology[a.edge]; !ok {
			a.rejected = "NoMatchingParent"
		} else if err := p.resolveRules(a); err != nil {
			return blocked, err
		}
	}
	sites := map[string][]site{}
	for _, host := range slices.Sorted(maps.Keys(groups)) {
		members := groups[host]
		first := members[0]
		edge := first.edge
		if first.rejected != "" {
			continue
		}
		s, err := p.resolveHost(host, members)
		if err != nil {
			return blocked, err
		}
		if len(s.rules) > 0 {
			sites[edge] = append(sites[edge], s)
		}
	}
	// A route can lose a match on one hostname and still serve another.
	for _, a := range attachments {
		if a.rejected == "" && len(a.rules) > 0 && !a.contributes {
			a.rejected = "MatchConflict"
		}
	}
	nodes := map[string]machine{}
	var failures []string
	p.wanted[firewallRules] = map[string]bool{}
	for _, edge := range slices.Sorted(maps.Keys(topology)) {
		for _, addr := range topology[edge] {
			if nodes[addr.node] == nil {
				nodes[addr.node] = machine{}
			}
			if len(sites[edge]) > 0 {
				nodes[addr.node][addr.ip] = append(nodes[addr.node][addr.ip], sites[edge]...)
			}
		}
	}
	for _, resource := range []schema.GroupVersionResource{tlsRoutes, tcpRoutes, udpRoutes} {
		extra, err := p.transport(resource, topology, nodes, groups)
		if err != nil {
			return blocked, err
		}
		attachments = append(attachments, extra...)
	}
	if err := p.publish(p, nodes); err != nil {
		return blocked, err
	}
	if len(p.firewallSources) > 0 {
		if err := p.firewall(nodes); err != nil {
			p.retry = errors.Join(p.retry, fmt.Errorf("reconcile FirewallRules: %w", err))
		}
	}
	for _, a := range attachments {
		if a.parent != nil && a.rejected == "" {
			if len(topology[a.edge]) == 0 {
				a.pending = "AddressNotAssigned"
			} else if a.tlsIssue != "" || a.backendIssue != "" {
				a.pending = "Pending"
			}
			for _, addr := range topology[a.edge] {
				if !p.programmed(addr.node) {
					a.pending = "Pending"
				}
			}
			if a.pending != "" && a.resource == routes && a.https() {
				for _, host := range a.route.Spec.Hostnames {
					p.keepAutomatic(string(host))
				}
			}
		}
		issues, err := a.report(p)
		if err != nil {
			return blocked, err
		}
		if issues != "" {
			failures = append(failures, fmt.Sprintf("%s %s/%s %s", a.item.GetKind(), a.item.GetNamespace(), a.item.GetName(), issues))
		}
	}
	for _, g := range []schema.GroupVersionResource{bindings, certificates} {
		if g == certificates && p.tlsIndex.err != nil {
			if transientAPIError(p.tlsIndex.err) {
				p.retry = errors.Join(p.retry, p.tlsIndex.err)
			}
			continue
		}
		if err := p.prune(g); err != nil {
			if transientAPIError(err) {
				p.retry = errors.Join(p.retry, err)
			}
			log.Printf("list or withdraw %s: %v", g.Resource, err)
		}
	}
	if len(failures) > 0 {
		blocked.Message = strings.Join(failures, " | ")
		return blocked, nil
	}
	return base.Result{State: base.Converged}, nil
}
