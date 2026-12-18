package talosconfig

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/netip"
	"reflect"
	"slices"
	"testing"
)

// Model the exact peerless DHCP patch independently of the renderer.
func peerlessRequest(t *testing.T, r Request) Request {
	t.Helper()
	r.AdditionalSANs = []netip.Addr{r.Endpoint}
	r.MeshIP = ip("10.68.0.1")
	r.Endpoint = r.MeshIP
	admin := object{"subnet": r.AdminIPv4.String()}
	key := make([]byte, 32)
	rand.Read(key)
	defer clear(key)
	patch, err := encode([]object{
		kind("LinkConfig", object{"name": r.Link, "up": true}),
		kind("DHCPv4Config", object{"name": r.Link, "clientIdentifier": "mac"}),
		kind("WireguardConfig", object{
			"name": "wg0", "up": true, "mtu": 1420, "listenPort": 51820,
			"privateKey": base64.StdEncoding.EncodeToString(key),
			"addresses":  []object{{"address": "10.68.0.1/32"}},
		}),
		kind("NetworkDefaultActionConfig", object{"ingress": "block"}),
		kind("NetworkRuleConfig", object{"name": "chomage-apid",
			"portSelector": object{"protocol": "tcp", "ports": []int{50000}}, "ingress": []object{admin}}),
		kind("NetworkRuleConfig", object{"name": "chomage-kube-api",
			"portSelector": object{"protocol": "tcp", "ports": []int{6443}}, "ingress": []object{{"subnet": podSubnet}, admin}}),
	})
	must(t, err)
	t.Cleanup(func() { clear(patch) })
	r.Link, r.NetworkPatch = "", patch
	return r
}

func altered(t *testing.T, raw []byte, id string, change func(object)) []byte {
	t.Helper()
	docs := documents(raw)
	for _, doc := range docs {
		if documentID(doc) == id {
			change(doc)
			out, err := encode(docs)
			must(t, err)
			t.Cleanup(func() { clear(out) })
			return out
		}
	}
	t.Fatal("missing test document", id)
	return nil
}

func TestPeerlessHubTarget(t *testing.T) {
	base := peerlessRequest(t, request())
	if !base.validTarget() {
		t.Fatal("peerless target rejected")
	}
	for name, change := range map[string]func(*Request){
		"worker":           func(r *Request) { r.Role = "worker" },
		"absent tunnel":    func(r *Request) { r.MeshIP = netip.Addr{} },
		"absent patch":     func(r *Request) { r.NetworkPatch = nil },
		"public endpoint":  func(r *Request) { r.Endpoint = ip("192.0.2.10") },
		"other endpoint":   func(r *Request) { r.Endpoint = ip("10.68.0.2") },
		"absent SAN":       func(r *Request) { r.AdditionalSANs = nil },
		"unrelated SAN":    func(r *Request) { r.AdditionalSANs = []netip.Addr{ip("192.0.2.10"), ip("192.0.2.11")} },
		"same SAN":         func(r *Request) { r.AdditionalSANs = []netip.Addr{r.MeshIP} },
		"absent admin":     func(r *Request) { r.AdminIPv4 = netip.Prefix{} },
		"wide admin":       func(r *Request) { r.AdminIPv4 = cidr("203.0.113.0/24") },
		"admin on tunnel":  func(r *Request) { r.AdminIPv4 = cidr("10.68.0.1/32") },
		"admin on host":    func(r *Request) { r.AdminIPv4 = cidr("192.0.2.10/32") },
		"conflicting link": func(r *Request) { r.Link = "ens3" },
	} {
		t.Run(name, func(t *testing.T) {
			r := base
			change(&r)
			if r.validTarget() {
				t.Fatal("unbound hub target accepted")
			}
		})
	}
}

func TestPeerlessHubIngress(t *testing.T) {
	base := peerlessRequest(t, request())
	if _, _, err := patches(base); err != nil {
		t.Fatal(err)
	}
	reject := func(t *testing.T, raw []byte) {
		t.Helper()
		r := base
		r.NetworkPatch = raw
		if first, body, err := patches(r); !errors.Is(err, errNetwork) || first != nil || body != nil {
			t.Fatal("untrusted network input reached the native merger")
		}
	}
	for name, ports := range map[string][]int{
		"wireguard": {51820}, "overlay": {4789}, "etcd": {2379, 2380}, "trustd": {50001}, "kubelet": {10250},
	} {
		t.Run(name, func(t *testing.T) {
			proto := "tcp"
			if name == "wireguard" || name == "overlay" {
				proto = "udp"
			}
			docs := append(documents(base.NetworkPatch), kind("NetworkRuleConfig", object{
				"name": "chomage-" + name, "portSelector": object{"protocol": proto, "ports": ports},
				"ingress": []object{{"subnet": "10.68.0.2/32"}},
			}))
			raw, err := encode(docs)
			must(t, err)
			defer clear(raw)
			reject(t, raw)
		})
	}
	for name, set := range map[string]func(object){
		"route":            func(w object) { w["routes"] = []object{{"destination": "10.68.0.2/32", "source": "10.68.0.1"}} },
		"malformed routes": func(w object) { w["routes"] = "unexpected" },
		"peer": func(w object) {
			w["peers"] = []object{{"publicKey": w["privateKey"], "allowedIPs": []string{"10.68.0.2/32"}}}
		},
		"malformed peers":    func(w object) { w["peers"] = []any{1} },
		"mtu":                func(w object) { w["mtu"] = 1400 },
		"host DNS collision": func(w object) { w["listenPort"] = 53 },
		"DHCP collision":     func(w object) { w["listenPort"] = 68 },
		"port collision":     func(w object) { w["listenPort"] = 4789 },
	} {
		t.Run(name, func(t *testing.T) { reject(t, altered(t, base.NetworkPatch, "WireguardConfig/wg0", set)) })
	}
	for _, name := range []string{"chomage-kube-api", "chomage-apid"} {
		t.Run(name, func(t *testing.T) {
			for _, ingress := range [][]object{
				{{"subnet": podSubnet}},
				{{"subnet": "203.0.113.9/32"}},
				{{"subnet": "10.10.0.0/16"}, {"subnet": base.AdminIPv4.String()}, {"subnet": podSubnet}},
				{{"subnet": base.AdminIPv4.String()}, {"subnet": base.AdminIPv4.String()}},
			} {
				reject(t, altered(t, base.NetworkPatch, "NetworkRuleConfig/"+name, func(rule object) { rule["ingress"] = ingress }))
			}
		})
	}
}

func TestNativePeerlessHub(t *testing.T) {
	r := peerlessRequest(t, synthetic(t))
	raw, err := Generate(t.Context(), r)
	must(t, err)
	defer clear(raw)
	docs := targetDocuments(raw, r)
	if !verifyControlPlaneNetwork(docs, r) ||
		!stringsMatch(list(docs[""], "machine", "certSANs"), []string{"10.68.0.1", "192.0.2.10"}) ||
		text(docs["KubeClusterConfig"], "endpoint") != "https://10.68.0.1:6443" ||
		!reflect.DeepEqual(docs["KubeFlannelCNIConfig"], kind("KubeFlannelCNIConfig", object{
			"backendType": "vxlan", "backendPort": 4789, "backendMTU": 1420, "extraArgs": []any{"--iface=wg0"},
		})) {
		t.Fatal("hub lost its control plane constraints")
	}
	wg := docs["WireguardConfig/wg0"]
	if wg["peers"] != nil || wg["routes"] != nil || number(wg, "listenPort") != 51820 {
		t.Fatal("unexpected day-one WireGuard paths")
	}
	t.Run("static uplink", func(t *testing.T) {
		static := r
		docs := documents(r.NetworkPatch)
		docs[0]["addresses"] = []object{{"address": "192.0.2.10/32"}}
		docs[0]["routes"] = []object{{"destination": "192.0.2.1/32"}, {"gateway": "192.0.2.1"}}
		patch, err := encode(slices.Delete(docs, 1, 2)) // remove DHCP
		must(t, err)
		defer clear(patch)
		static.NetworkPatch = patch
		config, err := Generate(t.Context(), static)
		must(t, err)
		clear(config)
		static.AdditionalSANs = []netip.Addr{ip("192.0.2.12")}
		if _, _, err := patches(static); !errors.Is(err, errNetwork) {
			t.Fatal("unrelated management SAN accepted for the static uplink")
		}
	})
	for _, extra := range []object{
		kind("DiscoveryServiceConfig", object{"name": "default", "endpoint": "https://discovery.invalid/"}),
		kind("KubeSpanConfig", object{"enabled": true}),
		kind("RoutingRuleConfig", object{"name": "1000", "table": "100"}),
	} {
		t.Run(documentID(extra), func(t *testing.T) {
			changed, err := encode(append(documents(raw), extra))
			must(t, err)
			defer clear(changed)
			if targetDocuments(changed, r) != nil {
				t.Fatal("additional network path accepted at transport")
			}
		})
	}
	for name, tc := range map[string]struct {
		id     string
		change func(object)
	}{
		"node":           {"KubeNodeConfig", func(d object) { d["nodeIP"] = object{} }},
		"kubelet":        {"KubeletConfig", func(d object) { d["extraArgs"] = object{"node-ip": "192.0.2.10"} }},
		"etcd":           {"", func(d object) { at(d, "cluster", "etcd").(object)["listenSubnets"] = []string{"0.0.0.0/0"} }},
		"discovery":      {"", func(d object) { d["cluster"].(object)["discovery"] = object{"enabled": true} }},
		"endpoint":       {"KubeClusterConfig", func(d object) { d["endpoint"] = "https://192.0.2.10:6443" }},
		"api":            {"KubeAPIServerConfig", func(d object) { d["extraArgs"] = object{"advertise-address": "192.0.2.10"} }},
		"server bind":    {"KubeAPIServerConfig", func(d object) { d["extraArgs"].(object)["bind-address"] = "10.68.0.1" }},
		"vxlan":          {"KubeFlannelCNIConfig", func(d object) { d["backendPort"] = 8472 }},
		"direct routing": {"KubeFlannelCNIConfig", func(d object) { d["backendExtraConfig"] = object{"DirectRouting": true} }},
		"peers":          {"WireguardConfig/wg0", func(d object) { d["peers"] = []object{{"publicKey": marker}} }},
		"services":       {"NetworkRuleConfig/chomage-apid", func(d object) { d["ingress"] = []object{{"subnet": "0.0.0.0/0"}} }},
	} {
		t.Run(name, func(t *testing.T) {
			changed := altered(t, raw, tc.id, tc.change)
			if verifyControlPlaneNetwork(targetDocuments(changed, r), r) {
				t.Fatal("changed hub accepted at transport")
			}
		})
	}
}

func TestNativeWorkerIdentity(t *testing.T) {
	hub, worker := network(t, synthetic(t))
	raw, err := Generate(t.Context(), worker)
	must(t, err)
	defer clear(raw)
	docs := targetDocuments(raw, worker)
	if !stringsMatch(list(docs[""], "machine", "certSANs"), []string{"10.68.0.2", "198.51.100.40"}) ||
		text(docs["KubeClusterConfig"], "endpoint") != hub.clusterEndpoint() || docs["KubeFlannelCNIConfig"] != nil {
		t.Fatal("worker received a control plane identity")
	}
	for _, forbidden := range []netip.Addr{hub.MeshIP, ip("192.0.2.10")} {
		r := worker
		r.AdditionalSANs = append(slices.Clone(r.AdditionalSANs), forbidden)
		if _, _, err := patches(r); !errors.Is(err, errNetwork) {
			t.Fatal("worker allowed to request a hub SAN")
		}
	}
}
