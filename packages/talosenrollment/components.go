package talosenrollment

import (
	"net/netip"
	"reflect"
	"slices"
	"strings"

	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/talos"
)

const apiHost = "api.chomage.invalid"
const apiURL = "https://" + apiHost + ":6443"

func endpoint(ip netip.Addr) string { return "https://" + ip.String() + ":6443" }

// Bind the same native documents for first installation and live edits.
// The generator's service account issuer stays fixed even for a single IP.
func bindComponents(data []byte, local talos.ConfigurationSpec, node network.View, servers []netip.Addr) ([]byte, error) {
	docs, err := parse(data)
	if err != nil {
		return nil, err
	}
	subnet := []string{node.Address + "/32"}
	store, cluster := docs.find("EtcdMemberConfig", ""), docs.find("KubeClusterConfig", "")
	if (store != nil) != (local.Etcd != "") || (cluster != nil) != (local.Kubernetes != "") ||
		text(child(docs.find("", ""), "machine"), "type") != local.Type {
		return nil, unknown("TalosConfiguration changed while rendering components")
	}
	if store != nil {
		store["advertisedSubnets"], store["listenSubnets"] = subnet, subnet
	}
	if cluster != nil {
		prism, kubeNode := docs.find("KubePrismConfig", ""), docs.find("KubeNodeConfig", "")
		if len(servers) == 0 || text(cluster, "endpoint") != apiURL || text(cluster, "clusterName") != local.Cluster ||
			kubeNode == nil || prism["port"] != 7445 || prism["readinessCheck"] != true {
			return nil, blocked("incomplete Kubernetes endpoints or KubePrism configuration")
		}
		kubeNode["nodeIP"] = object{"validSubnets": subnet}
		if len(servers) == 1 {
			cluster["endpoint"] = endpoint(servers[0])
		} else {
			for _, ip := range servers {
				docs = append(docs, doc("StaticHostConfig", object{"name": ip.String(), "hostnames": []string{apiHost}}))
			}
		}
		if local.Type == "controlplane" {
			api, flannel := docs.find("KubeAPIServerConfig", ""), docs.find("KubeFlannelCNIConfig", "")
			if api == nil || flannel == nil || flannel["backendPort"] != overlayPort ||
				text(child(docs.find("KubeServiceAccountConfig", ""), "issuer"), "issuerURL") != apiURL {
				return nil, blocked("unexpected Kubernetes control plane configuration")
			}
			api["certExtraSANs"] = []string{node.Address, apiHost}
			api["extraArgs"] = object{"advertise-address": node.Address}
			flannel["backendMTU"], flannel["extraArgs"] = mtu, []string{"--iface=wg0"}
		}
		if err := checkRanges(docs, node.Subnet); err != nil {
			return nil, err
		}
	}
	return docs.build()
}

func checkRanges(docs documents, networks ...netip.Prefix) error {
	cfg := docs.find("KubeNetworkConfig", "")
	for _, field := range []string{"podSubnets", "serviceSubnets"} {
		for _, raw := range list(cfg, field) {
			cidr, _ := raw.(string)
			prefix, err := netip.ParsePrefix(cidr)
			if err != nil || slices.ContainsFunc(networks, prefix.Overlaps) {
				return blocked("Kubernetes %s overlaps the machine or WireGuard network", field)
			}
		}
	}
	return nil
}

// An existing cluster may grow from a private IP to the shared name.
// Never replace a custom endpoint or an unrelated hosts entry.
func checkEndpoint(docs, want documents, servers []netip.Addr) error {
	old := text(docs.find("KubeClusterConfig", ""), "endpoint")
	if old != "" && old != text(want.find("KubeClusterConfig", ""), "endpoint") &&
		!(len(servers) > 1 && slices.ContainsFunc(servers, func(ip netip.Addr) bool { return old == endpoint(ip) })) {
		return blocked("Kubernetes endpoint change requires verified control plane membership")
	}
	for _, d := range docs {
		if text(d, "kind") != "StaticHostConfig" {
			continue
		}
		match := want.find("StaticHostConfig", text(d, "name"))
		for _, item := range list(d, "hostnames") {
			name, _ := item.(string)
			if strings.EqualFold(strings.TrimSuffix(name, "."), apiHost) && match == nil {
				return blocked("conflicting or withdrawn Kubernetes API host record")
			}
		}
		if match != nil && !reflect.DeepEqual(d, match) {
			return blocked("cannot replace an unrelated static host record")
		}
	}
	return nil
}

func (t *target) reconcileComponents(docs, want documents) (documents, bool, error) {
	hasEtcd := want.find("EtcdMemberConfig", "") != nil
	hasKube := want.find("KubeClusterConfig", "") != nil
	if !hasEtcd && (docs.find("EtcdCAConfig", "") != nil || docs.find("EtcdMemberConfig", "") != nil) ||
		!hasKube && (docs.find("KubeClusterConfig", "") != nil || docs.find("KubeAPIServerCAConfig", "") != nil) {
		return nil, false, blocked("removing etcd or Kubernetes requires separate recovery intent")
	}
	changed := false
	if hasKube {
		if err := checkEndpoint(docs, want, t.ingress.servers); err != nil {
			return nil, false, err
		}
		root := docs.find("", "")
		cluster := child(root, "cluster")
		if cluster == nil {
			cluster = object{}
			root["cluster"] = cluster
		}
		token := text(child(want.find("", ""), "cluster"), "token")
		if existing := text(cluster, "token"); existing != token {
			if existing != "" || token == "" {
				return nil, false, blocked("Kubernetes bootstrap token differs from installed trust")
			}
			cluster["token"] = token
			changed = true
		}
	}
	for _, d := range want {
		kind := text(d, "kind")
		if !strings.HasPrefix(kind, "Kube") && !strings.HasPrefix(kind, "Etcd") && kind != "StaticHostConfig" {
			continue
		}
		actual := docs.find(kind, text(d, "name"))
		if actual == nil {
			docs = append(docs, d)
			changed = true
			continue
		}
		// Talos omits taints entirely when scheduling is allowed. Manage only
		// the standard control-plane taint, preserving other node policy.
		control := kind == "KubeNodeConfig" && t.selection.Type == "controlplane"
		if control {
			const key = "node-role.kubernetes.io/control-plane"
			taints := child(actual, "taints")
			if old, ok := taints[key]; ok && old != "NoSchedule" {
				return nil, false, blocked("conflicting control-plane taint")
			}
			if value := child(d, "taints")[key]; taints[key] != value {
				if value == nil {
					delete(taints, key)
					if len(taints) == 0 {
						delete(actual, "taints")
					}
				} else if taints == nil {
					actual["taints"] = object{key: value}
				} else {
					taints[key] = value
				}
				changed = true
			}
		}
		// Trust, encryption, service account identity and established network
		// ranges cannot be rotated as a side effect of configuration edits.
		for field, value := range d {
			if control && field == "taints" || reflect.DeepEqual(actual[field], value) {
				continue
			}
			switch {
			case kind == "KubeletConfig" && field == "config":
				// Preserve unrelated kubelet settings on installed machines.
				cfg := child(actual, field)
				if cfg == nil {
					cfg = object{}
					actual[field] = cfg
				}
				if desired := child(d, field)["serverTLSBootstrap"]; cfg["serverTLSBootstrap"] != desired {
					cfg["serverTLSBootstrap"] = desired
					changed = true
				}
			case field == "image", kind == "KubeClusterConfig" && field == "endpoint", kind == "KubePrismConfig":
				actual[field] = value
				changed = true
			default:
				return nil, false, blocked("conflicting installed %s field %s", kind, field)
			}
		}
	}
	return docs, changed, nil
}
