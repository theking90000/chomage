package talosconfig

import (
	"bytes"
	"reflect"
	"strings"
)

func stringsMatch(items []any, expected []string) bool {
	if len(items) != len(expected) {
		return false
	}
	for i, value := range expected {
		if items[i] != value {
			return false
		}
	}
	return true
}
func pemMatches(actual, encoded string) bool {
	p := decodePEM(encoded)
	defer clear(p)
	return len(p) > 0 && bytes.Equal(bytes.TrimSpace(p), bytes.TrimSpace([]byte(actual)))
}

func documentID(doc object) string {
	id := text(doc, "kind")
	if name := text(doc, "name"); name != "" {
		id += "/" + name
	}
	return id
}

// Verify the native merger preserved every link, allowed source, port,
// route and tunnel key. Talos supplies hostDNS in its base resolver config.
func matchesNetwork(docs map[string]object, r Request) bool {
	raw := r.NetworkPatch
	if r.NodeCount == 1 {
		var err error
		raw, err = encode(single(r))
		if err != nil {
			return false
		}
	}
	expected := map[string]object{"ResolverConfig": kind("ResolverConfig", object{})}
	for _, doc := range documents(raw) {
		expected[documentID(doc)] = doc
	}
	expected["ResolverConfig"]["hostDNS"] = object{"enabled": true, "forwardKubeDNSToHost": true}
	for id, doc := range expected {
		if !reflect.DeepEqual(docs[id], doc) {
			return false
		}
	}
	for id, doc := range docs {
		switch text(doc, "kind") {
		case "NetworkRuleConfig", "NetworkDefaultActionConfig", "LinkConfig", "WireguardConfig", "DHCPv4Config", "ResolverConfig":
			if expected[id] == nil {
				return false
			}
		}
	}
	return true
}

func targetDocuments(raw []byte, r Request) map[string]object {
	docs := map[string]object{}
	for _, doc := range documents(raw) {
		id := documentID(doc)
		if id != "" && text(doc, "apiVersion") != "v1alpha1" {
			return nil
		}
		if docs[id] != nil {
			return nil
		}
		docs[id] = doc
	}
	root := docs[""]
	if text(root, "version") != "v1alpha1" || text(root, "machine", "type") != r.Role || at(root, "machine", "install") != nil ||
		!stringsMatch(list(root, "machine", "certSANs"), r.sans()) {
		return nil
	}
	expected := kind("UnattendedInstallConfig", object{
		"installer":    object{"image": r.Installer},
		"provisioning": object{"diskSelector": object{"match": `disk.dev_path == "` + r.Disk + `"`}, "wipe": false},
	})
	if !reflect.DeepEqual(docs["UnattendedInstallConfig"], expected) {
		return nil
	}
	host, cluster := docs["HostnameConfig"], docs["KubeClusterConfig"]
	if text(host, "hostname") != r.Hostname || host["auto"] != nil ||
		text(cluster, "clusterName") != r.Name || text(cluster, "endpoint") != r.clusterEndpoint() ||
		text(docs["NetworkDefaultActionConfig"], "ingress") != "block" || !matchesNetwork(docs, r) ||
		!stringsMatch(list(docs["KubeNetworkConfig"], "podSubnets"), []string{podSubnet}) ||
		!stringsMatch(list(docs["KubeNetworkConfig"], "serviceSubnets"), []string{serviceSubnet}) ||
		!strings.HasSuffix(text(docs["KubeletConfig"], "image"), ":"+r.KubernetesVersion) {
		return nil
	}
	node := docs["KubeNodeConfig"]
	wg := docs["WireguardConfig/wg0"]
	mesh := r.NodeCount > 1
	subnet := []string{r.MeshIP.String() + "/32"}
	if mesh != (wg != nil) || mesh && !stringsMatch(list(node, "nodeIP", "validSubnets"), subnet) {
		return nil
	}
	return docs
}

func verifyMachine(raw []byte, r Request, s *secrets) bool {
	docs := targetDocuments(raw, r)
	root := docs[""]
	if docs == nil || text(root, "machine", "token") != s.TrustdInfo.Token || text(root, "cluster", "token") != s.Secrets.BootstrapToken ||
		text(root, "machine", "ca", "crt") != s.Certs.OS.Crt {
		return false
	}
	node, wg := docs["KubeNodeConfig"], docs["WireguardConfig/wg0"]
	mesh := r.NodeCount > 1
	subnet := []string{r.MeshIP.String() + "/32"}
	if r.Role == "worker" {
		cas := list(docs["KubeAPIServerCAConfig"], "acceptedCAs")
		if len(cas) != 1 {
			return false
		}
		accepted, _ := cas[0].(string)
		return pemMatches(accepted, s.Certs.K8s.Crt) && s.excludesSigners(raw) &&
			text(root, "machine", "ca", "key") == "" && at(root, "cluster", "etcd") == nil &&
			docs["KubeAPIServerCAConfig"]["issuingCA"] == nil && docs["KubeAPIServerConfig"] == nil &&
			docs["KubeAggregatorCAConfig"] == nil && docs["KubeServiceAccountConfig"] == nil && docs["KubeEtcdEncryptionConfig"] == nil
	}
	if text(node, "taints", "node-role.kubernetes.io/control-plane") != "NoSchedule" ||
		text(root, "machine", "ca", "key") != s.Certs.OS.Key ||
		text(root, "cluster", "etcd", "ca", "crt") != s.Certs.Etcd.Crt || text(root, "cluster", "etcd", "ca", "key") != s.Certs.Etcd.Key {
		return false
	}
	for id, issuer := range map[string]ca{"KubeAPIServerCAConfig": s.Certs.K8s, "KubeAggregatorCAConfig": s.Certs.K8sAggregator} {
		if !pemMatches(text(docs[id], "issuingCA", "cert"), issuer.Crt) || !pemMatches(text(docs[id], "issuingCA", "key"), issuer.Key) {
			return false
		}
	}
	api, flannel := docs["KubeAPIServerConfig"], docs["KubeFlannelCNIConfig"]
	if !pemMatches(text(docs["KubeServiceAccountConfig"], "issuer", "privateKey"), s.Certs.K8sServiceAccount.Key) ||
		!stringsMatch(list(api, "certExtraSANs"), r.sans()) || !strings.HasSuffix(text(api, "image"), ":"+r.KubernetesVersion) ||
		!bytes.Contains(raw, []byte(s.Secrets.SecretboxEncryptionSecret+s.Secrets.AESCBCEncryptionSecret)) {
		return false
	}
	if !mesh {
		return text(flannel, "backendType") == "host-gw" && number(flannel, "backendPort") == 0
	}
	overlay := list(docs["NetworkRuleConfig/chomage-overlay"], "portSelector", "ports")
	return stringsMatch(list(root, "cluster", "etcd", "advertisedSubnets"), subnet) &&
		stringsMatch(list(root, "cluster", "etcd", "listenSubnets"), subnet) &&
		text(api, "extraArgs", "advertise-address") == r.MeshIP.String() &&
		text(flannel, "backendType") == "vxlan" && number(flannel, "backendMTU") == number(wg, "mtu") &&
		len(overlay) == 1 && overlay[0] == number(flannel, "backendPort") && stringsMatch(list(flannel, "extraArgs"), []string{"--iface=wg0"})
}
