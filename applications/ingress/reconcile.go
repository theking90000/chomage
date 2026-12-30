package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"slices"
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
	item                                       *u.Unstructured
	route                                      gw.HTTPRoute
	parent                                     object
	rules                                      []rule
	contributes                                bool
	edge                                       string
	rejected, backendIssue, dnsIssue, tlsIssue string
}

func (a *attachment) report(p *pass) error {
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
			{"DNSReady", "Ready", a.dnsIssue}, {"TLSReady", "Ready", a.tlsIssue},
		} {
			list = append(list, conditions(a.item, old, c.kind, cmp.Or(c.issue, c.success), c.issue == ""))
			if a.rejected != "" {
				break
			}
		}
		keep = append(keep, object{"parentRef": a.parent, "controllerName": controllerName, "conditions": list})
	}
	if len(keep) == len(parents) && a.parent == nil {
		return nil
	}
	if keep == nil {
		keep = []any{}
	}
	return p.status(routes, a.item, object{"parents": keep})
}

func (p *pass) attachments() ([]*attachment, error) {
	list, err := p.api(routes).List(p, meta.ListOptions{})
	if err != nil {
		return nil, err
	}
	// This is also the tie-break order for equally specific matches.
	slices.SortFunc(list.Items, func(a, b u.Unstructured) int {
		return cmp.Or(a.GetCreationTimestamp().Time.Compare(b.GetCreationTimestamp().Time), cmp.Compare(a.GetNamespace()+"/"+a.GetName(), b.GetNamespace()+"/"+b.GetName()))
	})
	var result []*attachment
	for i := range list.Items {
		a := &attachment{item: &list.Items[i]}
		if err := convert.FromUnstructured(a.item.Object, &a.route); err != nil {
			return nil, err
		}
		result = append(result, a)
		refs := a.route.Spec.ParentRefs
		for _, ref := range refs {
			if ptr.Deref(ref.Group, group) != group || ptr.Deref(ref.Kind, "Gateway") != "Gateway" || string(ptr.Deref(ref.Namespace, gw.Namespace(a.route.Namespace))) != ns {
				continue
			}
			a.edge = string(ref.Name)
			a.parent, err = convert.ToUnstructured(&ref)
			if err != nil {
				return nil, err
			}
			if len(refs) != 1 || ref.SectionName != nil || ref.Port != nil || len(a.route.Spec.Hostnames) == 0 || !supported(&a.route) {
				a.rejected = "UnsupportedValue"
			}
			break
		}
		if a.parent == nil || a.rejected != "" {
			continue
		}
		for _, key := range []string{"ingress.chomage.dev/dns", "ingress.chomage.dev/https"} {
			if v, ok := a.route.Annotations[key]; ok && v != "true" && v != "false" {
				a.rejected = "UnsupportedValue"
			}
		}
	}
	return result, nil
}

func (a *attachment) https() bool { return a.route.Annotations["ingress.chomage.dev/https"] != "false" }
func (a *attachment) dns() bool   { return a.route.Annotations["ingress.chomage.dev/dns"] != "false" }

// The first accepted route sets the Edge and publication policy for a hostname.
// Admit all names of a route together so a rejected route reserves nothing.
func groupHosts(attachments []*attachment) map[string][]*attachment {
	groups := map[string][]*attachment{}
	counts := map[string]int{}
	for _, a := range attachments {
		if a.parent == nil || a.rejected != "" {
			continue
		}
		seen := map[gw.Hostname]bool{}
		added := 0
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
				if first.edge != a.edge || first.dns() != a.dns() || first.https() != a.https() {
					a.rejected = "HostnameConflict"
					break
				}
			} else if a.https() {
				added++
			}
		}
		if a.rejected != "" {
			continue
		}
		if counts[a.edge]+added > 63 {
			a.rejected = "TooManyListeners"
			continue
		}
		counts[a.edge] += added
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

// Resolve DNS and TLS once per hostname. Service access and backend errors
// stay with the HTTPRoute that declared each rule.
func (p *pass) resolveHost(host string, members []*attachment) (site, error) {
	first := members[0]
	s := site{host: host, tls: first.https()}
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
		binding, err := p.ensure(bindings, "DNSBinding", hostnameID(host), object{"name": host, "edge": first.edge})
		if err != nil {
			if transientAPIError(err) {
				p.retry = errors.Join(p.retry, err)
			}
			log.Printf("DNSBinding for %s: %v", host, err)
			dnsIssue = "DNSUnavailable"
		} else if !current(binding, "Published") {
			dnsIssue = "PublicationPending"
		}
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
	blocked := base.Result{State: base.Blocked, Message: "check Gateway and HTTPRoute conditions"}
	class, err := p.api(classes).Get(p, "chomage", meta.GetOptions{})
	if err != nil {
		return blocked, err
	}
	name, _, _ := u.NestedString(class.Object, "spec", "controllerName")
	if name != controllerName || class.GetDeletionTimestamp() != nil {
		return blocked, fmt.Errorf("GatewayClass/chomage is terminating or belongs to another controller")
	}
	p.class = class
	// Disabling automation withdraws all our rules, even if Edge is offline.
	if len(p.firewallSources) == 0 {
		p.retry = p.prune(firewallRules)
	} else {
		p.retry = p.syncFirewallSources()
	}
	if err = p.status(classes, class, accepted(class)); err != nil {
		return blocked, err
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
	existing, err := p.api(gateways).List(p, meta.ListOptions{})
	if err != nil {
		return blocked, err
	}
	unavailable := map[string]bool{}
	for _, g := range existing.Items {
		if g.GetLabels()[owner] != "true" || g.GetDeletionTimestamp() != nil {
			unavailable[g.GetName()] = true
		}
	}
	p.tlsIndex = p.discoverCertificates(existing)
	// Decide claims from declarations before checking runtime availability.
	// An outage must never promote an incompatible route on another Edge.
	groups := groupHosts(attachments)
	for _, a := range attachments {
		if a.parent == nil || a.rejected != "" {
			continue
		}
		if _, ok := topology[a.edge]; !ok {
			a.rejected = "NoMatchingParent"
		} else if unavailable[a.edge] {
			a.rejected = "GatewayUnavailable"
		} else if err := p.resolveRules(a); err != nil {
			return blocked, err
		}
	}
	p.retainBindings = map[string]object{}
	hosts := map[string][]string{}
	sites := map[string][]site{}
	for _, host := range slices.Sorted(maps.Keys(groups)) {
		members := groups[host]
		first := members[0]
		edge := first.edge
		if first.rejected != "" {
			// Keep the existing DNS request during Gateway replacement. Do not
			// create new records pointing at an unavailable Gateway.
			if first.rejected == "GatewayUnavailable" && first.dns() {
				p.retainBindings[hostnameID(host)] = object{"name": host, "edge": edge}
			}
			continue
		}
		s, err := p.resolveHost(host, members)
		if err != nil {
			return blocked, err
		}
		if s.tls {
			hosts[edge] = append(hosts[edge], host)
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
	waiting := false
	gatewaysComplete := true
	p.wanted[firewallRules] = map[string]bool{}
	managed := map[string]*u.Unstructured{}
	for _, edge := range slices.Sorted(maps.Keys(topology)) {
		gateway, err := p.ensure(gateways, "Gateway", edge, gatewaySpec(hosts[edge], p.tlsIndex.selected))
		if err != nil {
			if transientAPIError(err) {
				return blocked, err
			}
			log.Print(err)
			gatewaysComplete = false
			// Only these machines have an incomplete view of shared listeners.
			// Preserve their ports while continuing to reconcile sources.
			for _, addr := range topology[edge] {
				p.wanted[firewallRules][firewallName(addr.node)] = true
			}
			waiting = true
			for _, a := range attachments {
				if a.edge == edge && a.rejected == "" {
					a.rejected = "GatewayUnavailable"
				}
			}
			continue
		}
		managed[edge] = gateway
		for _, addr := range topology[edge] {
			if nodes[addr.node] == nil {
				nodes[addr.node] = machine{}
			}
			if len(sites[edge]) > 0 {
				nodes[addr.node][addr.ip] = append(nodes[addr.node][addr.ip], sites[edge]...)
			}
		}
	}
	if err := p.publish(p, nodes); err != nil {
		return blocked, err
	}
	if len(p.firewallSources) > 0 {
		if err := p.firewall(nodes); err != nil {
			p.retry = errors.Join(p.retry, fmt.Errorf("reconcile FirewallRules: %w", err))
		}
	}
	for edge, gateway := range managed {
		status := accepted(gateway)
		old, _, _ := u.NestedSlice(gateway.Object, "status", "conditions")
		reason := "Programmed"
		if len(topology[edge]) == 0 {
			reason = "AddressNotAssigned"
		}
		// Gateway v1 bounds status.addresses only. Program and check every node.
		const maxAddresses = 16
		for i, addr := range topology[edge] {
			if i < maxAddresses {
				status["addresses"] = appendAddress(status, addr.ip)
			}
			if !p.programmed(addr.node) {
				reason = "Pending"
			}
		}
		for _, a := range attachments {
			if a.edge == edge && a.rejected == "" && (a.tlsIssue != "" || a.backendIssue != "") {
				reason = "Pending"
			}
		}
		if reason != "Programmed" {
			// Retain the previous automatic request until the replacement reaches Envoy.
			for _, h := range hosts[edge] {
				p.keepAutomatic(h)
			}
		}
		waiting = waiting || reason != "Programmed"
		status["conditions"] = append(status["conditions"].([]any), conditions(gateway, old, "Programmed", reason, reason == "Programmed"))
		if len(topology[edge]) > maxAddresses {
			status["conditions"] = append(status["conditions"].([]any), conditions(gateway, old, "AddressesTruncated", "GatewayAddressLimit", true))
		}
		if err := p.status(gateways, gateway, status); err != nil {
			return blocked, err
		}
	}
	for _, a := range attachments {
		if a.rejected+a.backendIssue+a.dnsIssue+a.tlsIssue != "" {
			waiting = true
		}
		if err := a.report(p); err != nil {
			return blocked, err
		}
	}
	for _, g := range []schema.GroupVersionResource{gateways, bindings, certificates} {
		if g == certificates && (!gatewaysComplete || p.tlsIndex.err != nil) {
			if transientAPIError(p.tlsIndex.err) {
				p.retry = errors.Join(p.retry, p.tlsIndex.err)
			}
			continue
		}
		if err := p.prune(g); err != nil {
			if g == gateways {
				return blocked, err
			}
			if transientAPIError(err) {
				p.retry = errors.Join(p.retry, err)
			}
			log.Printf("list or withdraw %s: %v", g.Resource, err)
		}
	}
	if waiting {
		return blocked, nil
	}
	return base.Result{State: base.Converged}, nil
}

func appendAddress(status object, ip string) []any {
	values, _ := status["addresses"].([]any)
	return append(values, object{"type": "IPAddress", "value": ip})
}
