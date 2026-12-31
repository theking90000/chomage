package main

import (
	"errors"
	"fmt"

	_ "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/tcp_proxy/v3"
	_ "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/udp/udp_proxy/v3"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/utils/ptr"
	gw "sigs.k8s.io/gateway-api/apis/v1"
)

// TCPRoute and UDPRoute share this subset of the v1 schema.
type transportRoute struct {
	Spec struct {
		ParentRefs []gw.ParentReference `json:"parentRefs"`
		Rules      []struct {
			BackendRefs []gw.BackendRef `json:"backendRefs"`
		} `json:"rules"`
	} `json:"spec"`
}

// HTTP claims its sockets first. Within a protocol, admit whole routes in
// creation order, including across Edges that overlap on just one machine.
func (p *pass) transport(resource schema.GroupVersionResource, topology map[string][]address, nodes map[string]machine) ([]*attachment, error) {
	items, err := p.ordered(resource)
	if err != nil {
		return nil, err
	}
	var result []*attachment
	protocol := core.ProtocolTCP
	if resource == udpRoutes {
		protocol = core.ProtocolUDP
	}
	for i := range items {
		a := &attachment{resource: resource, item: &items[i]}
		result = append(result, a)
		var route transportRoute
		if err := convert.FromUnstructured(a.item.Object, &route); err != nil {
			return nil, err
		}
		spec := route.Spec
		if err := a.selectEdge(spec.ParentRefs); err != nil {
			return nil, err
		}
		if a.parent == nil || a.rejected != "" {
			continue
		}
		addresses, exists := topology[a.edge]
		if !exists {
			a.rejected = "NoMatchingParent"
			continue
		}
		reserved := protocol == core.ProtocolTCP && reservedTCP(a.port) || protocol == core.ProtocolUDP && a.port == 4789
		if a.port < 1 || a.port > 65535 || reserved || len(spec.Rules) != 1 || len(spec.Rules[0].BackendRefs) != 1 {
			a.rejected = "UnsupportedValue"
			continue
		}
		ref := spec.Rules[0].BackendRefs[0]
		if ptr.Deref(ref.Group, "") != "" || ptr.Deref(ref.Kind, "Service") != "Service" || ref.Port == nil || ptr.Deref(ref.Weight, 1) <= 0 {
			a.rejected = "UnsupportedValue"
			continue
		}
		s := site{transport: string(protocol), port: a.port}
		for _, addr := range addresses {
			for _, other := range nodes[addr.node][addr.ip] {
				if s.conflicts(other) {
					a.rejected = "PortConflict"
				}
			}
		}
		if a.rejected != "" {
			continue
		}
		source := a.item.GetNamespace()
		target := string(ptr.Deref(ref.Namespace, gw.Namespace(source)))
		key := serviceRef{gw.Kind(a.item.GetKind()), source, target, ref.Name}
		var b backend
		err := p.authorizeService(key)
		if err == nil {
			b, err = p.backend(p, target, ref, protocol)
			if source != target {
				b.grant = &key
			}
		}
		if err != nil {
			if transientAPIError(err) {
				return nil, err
			}
			a.backendIssue = "BackendUnavailable"
			if errors.Is(err, errRefNotPermitted) {
				a.backendIssue = "RefNotPermitted"
			}
			// Keep the claim while unavailable. Never open a socket for a denied backend.
			b = backend{name: invalidBackend}
		}
		s.rules = []rule{{backends: []backend{b}}}
		for _, addr := range addresses {
			nodes[addr.node][addr.ip] = append(nodes[addr.node][addr.ip], s)
		}
	}
	return result, nil
}

func (s site) conflicts(other site) bool {
	if (other.transport == "UDP") != (s.transport == "UDP") {
		return false
	}
	return other.port == s.port || other.tls && s.port == 443
}

func (s site) transportListener(ip string) object {
	name := fmt.Sprintf("%s/%s/%d", ip, s.transport, s.port)
	addr := socket(ip, s.port)
	l := object{"name": name, "address": addr}
	cluster := s.rules[0].backends[0].name
	if s.transport == "UDP" {
		addr["socket_address"].(object)["protocol"] = "UDP"
		l["udp_listener_config"] = object{}
		l["listener_filters"] = []object{object{"name": "envoy.filters.udp_listener.udp_proxy", "typed_config": object{
			"@type": typePrefix + "filters.udp.udp_proxy.v3.UdpProxyConfig", "stat_prefix": "udp", "cluster": cluster,
		}}}
	} else {
		l["filter_chains"] = []object{tcpChain(cluster)}
	}
	return l
}

func tcpChain(cluster string) object {
	return object{"filters": []object{object{"name": "envoy.filters.network.tcp_proxy", "typed_config": object{
		"@type": typePrefix + "filters.network.tcp_proxy.v3.TcpProxy", "stat_prefix": "tcp", "cluster": cluster,
	}}}}
}
