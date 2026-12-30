package talosenrollment

import (
	"net/netip"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/talos"
)

const (
	talosPodRule = "chomage-talos-pods"
	trustRule    = "chomage-trustd"
	etcdRule     = "chomage-etcd"
	kubeRule     = "chomage-kube-api"
	kubeletRule  = "chomage-kubelet"
	overlayRule  = "chomage-overlay"
	overlayPort  = 4789
)

// trustd and etcd require an enrolled node role.
type clusterIngress struct {
	roles, kubernetes map[string]string
	servers           []netip.Addr
	incomplete        bool
}

// Use the desired Talos documents for both initial installation and live edits.
func (a clusterIngress) rules(base documents, node network.View) documents {
	controlPlane := text(child(base.find("", ""), "machine"), "type") == "controlplane"
	var nodes, control, api, pods, overlay, kubelet []any
	for _, peer := range node.Topology.Peers {
		for _, ip := range peer.AllowedIPs {
			source := object{"subnet": ip}
			switch a.kubernetes[ip] {
			case "controlplane":
				kubelet = append(kubelet, source)
				fallthrough
			case "worker":
				overlay = append(overlay, source)
			}
			if !controlPlane {
				continue
			}
			api = append(api, source)
			switch a.roles[ip] {
			case "controlplane":
				control = append(control, source)
				fallthrough
			case "worker":
				nodes = append(nodes, source)
			}
		}
	}
	// Requests to the Kubernetes and Talos Services can reach the host API with the
	// original pod source address after destination NAT.
	if controlPlane {
		for _, subnet := range list(base.find("KubeNetworkConfig", ""), "podSubnets") {
			pods = append(pods, object{"subnet": subnet})
		}
		api = append(api, pods...)
	}
	var docs documents
	if len(nodes) > 0 {
		docs = append(docs, rule(trustRule, "tcp", nodes, 50001))
	}
	if len(control) > 0 {
		docs = append(docs, rule(etcdRule, "tcp", control, 2379, 2380))
	}
	if len(api) > 0 {
		docs = append(docs, rule(kubeRule, "tcp", api, 6443))
	}
	if len(pods) > 0 && base.find("KubeTalosAPIAccessConfig", "") != nil {
		docs = append(docs, rule(talosPodRule, "tcp", pods, apiPort))
	}
	if len(kubelet) > 0 {
		docs = append(docs, rule(kubeletRule, "tcp", kubelet, 10250))
	}
	if len(overlay) > 0 {
		docs = append(docs, rule(overlayRule, "udp", overlay, overlayPort))
	}
	return docs
}

// Only the per-rule Talos documents with individual source addresses can
// supplement the control-plane grant. Keep rejecting arbitrary overrides.
func kubeletGrant(d object) bool {
	uid, ok := strings.CutPrefix(text(d, "name"), "chomage-firewall-")
	ingress := list(d, "ingress")
	if !ok || !talos.ValidUUID(uid) || len(ingress) == 0 {
		return false
	}
	for _, entry := range ingress {
		src, _ := entry.(object)
		prefix, err := netip.ParsePrefix(text(src, "subnet"))
		if err != nil || !prefix.IsSingleIP() {
			return false
		}
	}
	return true
}

// Keep unrelated firewall rules, but do not claim a private port is
// restricted when another rule could also admit connections to it.
func overlapsClusterPorts(d object, kubernetes bool) bool {
	selector := child(d, "portSelector")
	var ports []int
	switch text(selector, "protocol") {
	case "tcp":
		ports = []int{50001, 2379, 2380, 6443}
		if kubernetes && !kubeletGrant(d) {
			ports = append(ports, 10250)
		}
	case "udp":
		if kubernetes {
			ports = []int{overlayPort}
		}
	}
	if len(ports) == 0 {
		return false
	}
	for _, p := range list(selector, "ports") {
		switch v := p.(type) {
		case int:
			if slices.Contains(ports, v) {
				return true
			}
		case string:
			a, b, ok := strings.Cut(v, "-")
			lo, e1 := strconv.Atoi(a)
			hi, e2 := strconv.Atoi(b)
			if !ok || e1 != nil || e2 != nil {
				return true
			}
			for _, port := range ports {
				if lo <= port && port <= hi {
					return true
				}
			}
		default:
			return true
		}
	}
	return false
}

// Peer roles can change without altering any WireGuard routes. Reconcile
// the named rules even when the network publication is unchanged.
func (a clusterIngress) reconcile(docs, base documents, node network.View) (documents, bool, error) {
	want := a.rules(base, node)
	var kept documents
	changed := false
	for _, d := range docs {
		if text(d, "kind") != "NetworkRuleConfig" {
			kept = append(kept, d)
			continue
		}
		name := text(d, "name")
		switch name {
		case talosPodRule, trustRule, etcdRule, kubeRule, kubeletRule, overlayRule:
			next := want.find("NetworkRuleConfig", name)
			if !reflect.DeepEqual(d, next) {
				if a.incomplete && name != kubeRule && name != talosPodRule {
					return nil, false, unknown("cannot change existing cluster ingress with incomplete peer declarations")
				}
				changed = true
			}
		default:
			if overlapsClusterPorts(d, a.kubernetes != nil) {
				return nil, false, blocked("another firewall rule covers a managed cluster port")
			}
			kept = append(kept, d)
		}
	}
	for _, d := range want {
		if docs.find("NetworkRuleConfig", text(d, "name")) == nil {
			changed = true
		}
	}
	if !changed {
		return docs, false, nil
	}
	return append(kept, want...), true, nil
}
