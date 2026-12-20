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
	if !r.MeshIP.IsValid() {
		var err error
		raw, err = encode(single(r))
		if err != nil {
			return false
		}
	}
	network := documents(raw)
	if r.MeshIP.IsValid() {
		if _, _, ok := mesh(r, network); !ok {
			return false
		}
	}
	expected := map[string]object{"ResolverConfig": kind("ResolverConfig", object{})}
	network = append(network, r.additional...)
	for _, doc := range append(network, r.apiHosts...) {
		expected[documentID(doc)] = doc
	}
	expected["ResolverConfig"]["hostDNS"] = object{"enabled": true, "forwardKubeDNSToHost": true}
	for id, doc := range expected {
		if !reflect.DeepEqual(docs[id], doc) {
			return false
		}
	}
	for id, doc := range docs {
		if expected[id] != nil {
			continue
		}
		if r.MeshIP.IsValid() && !nativeMeshDocument(id, r.Role) {
			return false
		}
		switch text(doc, "kind") {
		case "NetworkRuleConfig", "NetworkDefaultActionConfig", "LinkAliasConfig", "LinkConfig", "WireguardConfig", "DHCPv4Config", "ResolverConfig":
			return false
		}
	}
	return true
}

// Only the pinned generator's non-network documents may accompany the
// verified mesh. An additional route, discovery service or alternative
// tunnel can change traffic paths without modifying the expected wg0.
func nativeMeshDocument(id, role string) bool {
	switch id {
	case "", "DiscoveryIdentityConfig", "UnattendedInstallConfig", "VolumeConfig/EPHEMERAL",
		"FilesystemTrimConfig", "SecurityProfileConfig", "HostnameConfig", "KubeClusterConfig",
		"KubeNodeConfig", "KubeletConfig", "KubeNetworkConfig", "KubeAPIServerCAConfig", "KubePrismConfig":
		return true
	case "KubeAggregatorCAConfig", "KubeAdmissionControlConfig/PodSecurity", "KubeAuditPolicyConfig",
		"KubeAuthenticationConfig", "KubeAuthorizerConfig/node", "KubeAuthorizerConfig/rbac",
		"KubeEtcdEncryptionConfig", "KubeServiceAccountConfig", "KubeAPIServerConfig",
		"KubeControllerManagerConfig", "KubeSchedulerConfig", "KubeProxyConfig", "KubeFlannelCNIConfig", "KubeCoreDNSConfig":
		return role == "controlplane"
	}
	return false
}

func targetDocuments(raw []byte, r Request) map[string]object {
	// The pinned worker generator emits neither comments nor directives.
	// Both disappear during YAML decoding and could carry other credentials.
	if r.Role == "worker" && bytes.ContainsAny(raw, "#%") {
		return nil
	}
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
	if r.MeshIP.IsValid() != (wg != nil) {
		return nil
	}
	if wg != nil {
		machine, _ := root["machine"].(object)
		features, _ := machine["features"].(object)
		cl, _ := root["cluster"].(object)
		if !only(machine, "type", "token", "ca", "certSANs", "features") || !only(cl, "token", "etcd") ||
			!only(features, "diskQuotaSupport") ||
			!only(cluster, "apiVersion", "kind", "clusterName", "endpoint") ||
			!only(node, "apiVersion", "kind", "nodeIP", "labels", "taints") ||
			!reflect.DeepEqual(node["nodeIP"], object{"validSubnets": []any{r.MeshIP.String() + "/32"}}) ||
			!only(docs["KubeNetworkConfig"], "apiVersion", "kind", "dnsDomain", "podSubnets", "serviceSubnets") ||
			text(docs["KubeNetworkConfig"], "dnsDomain") != "cluster.local" ||
			!only(docs["KubeletConfig"], "apiVersion", "kind", "image", "config", "defaultRuntimeSeccompProfileEnabled") ||
			!reflect.DeepEqual(docs["KubeletConfig"]["config"], object{}) ||
			!reflect.DeepEqual(docs["KubePrismConfig"], kind("KubePrismConfig", object{"port": 7445})) {
			return nil
		}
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
	if identity := docs["DiscoveryIdentityConfig"]; r.MeshIP.IsValid() &&
		(text(identity, "clusterID") != s.Cluster.ID || text(identity, "clusterSecret") != s.Cluster.Secret) {
		return false
	}
	if r.Role == "worker" {
		if r.workerTrust.TalosCA != "" && !verifyWorkerDocuments(docs, r, r.workerTrust) {
			return false
		}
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
	if text(root, "machine", "ca", "key") != s.Certs.OS.Key ||
		text(root, "cluster", "etcd", "ca", "crt") != s.Certs.Etcd.Crt || text(root, "cluster", "etcd", "ca", "key") != s.Certs.Etcd.Key {
		return false
	}
	for id, issuer := range map[string]ca{"KubeAPIServerCAConfig": s.Certs.K8s, "KubeAggregatorCAConfig": s.Certs.K8sAggregator} {
		if !pemMatches(text(docs[id], "issuingCA", "cert"), issuer.Crt) || !pemMatches(text(docs[id], "issuingCA", "key"), issuer.Key) {
			return false
		}
	}
	return pemMatches(text(docs["KubeServiceAccountConfig"], "issuer", "privateKey"), s.Certs.K8sServiceAccount.Key) &&
		bytes.Contains(raw, []byte(s.Secrets.SecretboxEncryptionSecret+s.Secrets.AESCBCEncryptionSecret)) &&
		verifyControlPlaneNetwork(docs, r)
}

// verifyControlPlaneNetwork runs after targetDocuments, both for the
// generation check and the independent installation transport check.
func verifyControlPlaneNetwork(docs map[string]object, r Request) bool {
	if r.serviceAccountIssuer != "" && text(docs["KubeServiceAccountConfig"], "issuer", "issuerURL") != r.serviceAccountIssuer {
		return false
	}
	for id, requests := range controlPlaneRequests {
		if !reflect.DeepEqual(docs[id]["resources"], object{"requests": requests}) {
			return false
		}
	}
	api, flannel := docs["KubeAPIServerConfig"], docs["KubeFlannelCNIConfig"]
	if r.Role != "controlplane" || !stringsMatch(list(api, "certExtraSANs"), r.sans()) ||
		!strings.HasSuffix(text(api, "image"), ":"+r.KubernetesVersion) ||
		text(docs["KubeNodeConfig"], "taints", "node-role.kubernetes.io/control-plane") != "NoSchedule" {
		return false
	}
	if !r.MeshIP.IsValid() {
		return text(flannel, "backendType") == "host-gw" && number(flannel, "backendPort") == 0
	}
	overlay := hubOverlayPort
	if r.NodeCount > 1 {
		ports := list(docs["NetworkRuleConfig/chomage-overlay"], "portSelector", "ports")
		if len(ports) != 1 {
			return false
		}
		overlay, _ = ports[0].(int)
	}
	subnet := []string{r.MeshIP.String() + "/32"}
	etcd, _ := at(docs[""], "cluster", "etcd").(object)
	return only(etcd, "ca", "advertisedSubnets", "listenSubnets") &&
		stringsMatch(list(etcd, "advertisedSubnets"), subnet) && stringsMatch(list(etcd, "listenSubnets"), subnet) &&
		only(api, "apiVersion", "kind", "image", "certExtraSANs", "extraArgs", "resources") &&
		reflect.DeepEqual(api["extraArgs"], object{"advertise-address": r.MeshIP.String()}) &&
		reflect.DeepEqual(flannel, kind("KubeFlannelCNIConfig", object{"backendType": "vxlan", "backendPort": overlay,
			"backendMTU": number(docs["WireguardConfig/wg0"], "mtu"), "extraArgs": []any{"--iface=wg0"}}))
}
