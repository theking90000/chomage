package talosconfig

import (
	"bytes"
	"io"
	"net/netip"
	"regexp"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/infrastructure/networking"
)

type object = map[string]any

func at(o object, keys ...string) any {
	var v any = o
	for _, key := range keys {
		m, _ := v.(object)
		v = m[key]
	}
	return v
}
func list(o object, keys ...string) []any  { v, _ := at(o, keys...).([]any); return v }
func text(o object, keys ...string) string { v, _ := at(o, keys...).(string); return v }
func number(o object, keys ...string) int  { v, _ := at(o, keys...).(int); return v }
func kind(name string, fields object) object {
	fields["apiVersion"] = "v1alpha1"
	fields["kind"] = name
	return fields
}
func plain(n *yaml.Node, depth int) bool {
	if depth > 32 || n.Anchor != "" || n.Alias != nil || n.Tag == "!!merge" || n.Style&yaml.TaggedStyle != 0 {
		return false
	}
	for i, child := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 && child.Tag != "!!str" {
			return false
		}
		if !plain(child, depth+1) {
			return false
		}
	}
	return true
}
func documents(raw []byte) []object {
	d := yaml.NewDecoder(bytes.NewReader(raw))
	var out []object
	for {
		var n yaml.Node
		err := d.Decode(&n)
		if err == io.EOF {
			return out
		}
		if err != nil || len(out) >= 96 || !plain(&n, 0) {
			return nil
		}
		var doc object
		if n.Decode(&doc) != nil || len(doc) == 0 {
			return nil
		}
		out = append(out, doc)
	}
}
func encode(docs []object) ([]byte, error) {
	var b bytes.Buffer
	w := yaml.NewEncoder(&b)
	w.SetIndent(2)
	for _, doc := range docs {
		if w.Encode(doc) != nil {
			clear(b.Bytes())
			return nil, errNetwork
		}
	}
	if w.Close() != nil || b.Len() > limit {
		clear(b.Bytes())
		return nil, errNetwork
	}
	return b.Bytes(), nil
}

var physical = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,14}$`)

func validLink(name string) bool {
	return physical.MatchString(name) && name != "lo" && name != "wg0" && name != "kubespan" && name != "siderolink"
}
func validAdmin(admin netip.Prefix) bool {
	return admin.Bits() == 32 && admin.Addr().Is4() && hostAddress(admin.Addr())
}

func validSingle(r Request) bool {
	if !validLink(r.Link) || !validAdmin(r.AdminIPv4) || len(r.Resolvers) > 8 {
		return false
	}
	for _, dns := range r.Resolvers {
		if !dns.Is4() || !hostAddress(dns) {
			return false
		}
	}
	if r.IPv4 == (netip.Prefix{}) {
		return !r.Gateway4.IsValid()
	}
	ip, gw := r.IPv4.Addr(), r.Gateway4
	if !ip.Is4() || !gw.Is4() || r.IPv4.Bits() < 1 || !ip.IsGlobalUnicast() || (!gw.IsGlobalUnicast() && !gw.IsLinkLocalUnicast()) || ip == gw {
		return false
	}
	if r.IPv4.Bits() < 31 {
		for _, a := range []netip.Addr{ip, gw} {
			if r.IPv4.Contains(a) && (a == r.IPv4.Masked().Addr() || !r.IPv4.Contains(a.Next())) {
				return false
			}
		}
	}
	return !r.IPv4.Overlaps(pods) && !r.IPv4.Overlaps(services) && !pods.Contains(gw) && !services.Contains(gw)
}

func uplinkAlias(mac string) object {
	return kind("LinkAliasConfig", object{"name": networking.UplinkAlias,
		"selector": object{"match": networking.UplinkSelector(mac)}})
}

func single(r Request) []object {
	name := r.Link
	var docs []object
	if r.uplinkMAC != "" {
		name = networking.UplinkAlias
		docs = append(docs, uplinkAlias(r.uplinkMAC))
	}
	link := kind("LinkConfig", object{"name": name, "up": true})
	docs = append(docs, link)
	if !r.IPv4.IsValid() {
		docs = append(docs, kind("DHCPv4Config", object{"name": name, "clientIdentifier": "mac"}))
	} else {
		link["addresses"] = []object{{"address": r.IPv4.String()}}
		var routes []object
		if !r.IPv4.Contains(r.Gateway4) {
			routes = append(routes, object{"destination": r.Gateway4.String() + "/32"})
		}
		link["routes"] = append(routes, object{"gateway": r.Gateway4.String()})
	}
	if len(r.Resolvers) > 0 {
		var addresses []object
		for _, ip := range r.Resolvers {
			addresses = append(addresses, object{"address": ip.String()})
		}
		docs = append(docs, kind("ResolverConfig", object{"nameservers": addresses}))
	}
	docs = append(docs, kind("NetworkDefaultActionConfig", object{"ingress": "block"}))
	allow := func(name string, port int, sources ...string) {
		slices.Sort(sources)
		var ingress []object
		for _, source := range slices.Compact(sources) {
			ingress = append(ingress, object{"subnet": source})
		}
		docs = append(docs, kind("NetworkRuleConfig", object{"name": "chomage-" + name,
			"portSelector": object{"protocol": "tcp", "ports": []int{port}}, "ingress": ingress}))
	}
	admin, host := r.AdminIPv4.String(), r.Endpoint.String()+"/32"
	allow("apid", 50000, admin)
	allow("kube-api", 6443, admin, host, podSubnet)
	allow("kubelet", 10250, host)
	return docs
}

// Keep the pinned Talos CPU defaults when supplying explicit requests.
var controlPlaneRequests = map[string]object{
	"KubeAPIServerConfig":         {"cpu": "200m", "memory": "384Mi"},
	"KubeControllerManagerConfig": {"cpu": "50m", "memory": "128Mi"},
	"KubeSchedulerConfig":         {"cpu": "10m", "memory": "48Mi"},
}

func patches(r Request) ([]byte, []byte, error) {
	// Native generation sets HostnameConfig.auto and a default VXLAN port.
	// Delete those documents before setting the exact static replacements.
	remove := []object{kind("HostnameConfig", object{"$patch": "delete"})}
	main := object{"machine": object{"certSANs": r.sans()}}
	docs := []object{main, kind("HostnameConfig", object{"hostname": r.Hostname})}
	api := kind("KubeAPIServerConfig", object{"certExtraSANs": r.sans()})
	flannel := kind("KubeFlannelCNIConfig", object{"backendType": "host-gw"})
	if !r.MeshIP.IsValid() {
		docs = append(docs, single(r)...)
	} else {
		network := documents(r.NetworkPatch)
		mtu, port, ok := mesh(r, network)
		if !ok {
			return nil, nil, errNetwork
		}
		subnets := []string{r.MeshIP.String() + "/32"}
		docs = append(docs, kind("KubeNodeConfig", object{"nodeIP": object{"validSubnets": subnets}}))
		if r.Role == "controlplane" {
			// Talos defaults the service account issuer to the cluster URL.
			// Preserve the existing issuer when introducing a new endpoint.
			if r.serviceAccountIssuer != "" {
				docs = append(docs, kind("KubeServiceAccountConfig", object{"issuer": object{"issuerURL": r.serviceAccountIssuer}}))
			}
			main["cluster"] = object{"etcd": object{"advertisedSubnets": subnets, "listenSubnets": subnets}}
			api["extraArgs"] = object{"advertise-address": r.MeshIP.String()}
			flannel = kind("KubeFlannelCNIConfig", object{"backendType": "vxlan", "backendPort": port, "backendMTU": mtu, "extraArgs": []string{"--iface=wg0"}})
		}
		docs = append(docs, network...)
		docs = append(docs, r.additional...)
		docs = append(docs, r.apiHosts...)
	}
	if r.Role == "controlplane" {
		remove = append(remove, kind("KubeFlannelCNIConfig", object{"$patch": "delete"}))
		for _, doc := range []object{api, kind("KubeControllerManagerConfig", object{}), kind("KubeSchedulerConfig", object{})} {
			doc["resources"] = object{"requests": controlPlaneRequests[text(doc, "kind")]}
			docs = append(docs, doc)
		}
		docs = append(docs, flannel)
	}
	first, err := encode(remove)
	if err != nil {
		return nil, nil, err
	}
	body, err := encode(docs)
	return first, body, err
}
