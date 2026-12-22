package talosconfig

import (
	"errors"
	"maps"
	"net/netip"
	"reflect"
	"slices"
	"strings"

	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

// Talos 1.14's KubePrism takes a cluster endpoint and discovered nodes.
// With public discovery disabled the endpoint must work on its own, even
// before Kubernetes or CoreDNS is available. The static records are local
// to the machine. Talos includes the endpoint name in its serving cert.
const (
	privateAPIHost = "api.chomage.invalid"
	privateAPIURL  = "https://" + privateAPIHost + ":6443"
)

func apiRecord(ip string) object {
	return kind("StaticHostConfig", object{"name": ip, "hostnames": []any{privateAPIHost}})
}

func apiRecords(t *networkplan.ResolvedNetwork) []object {
	var records []object
	// Include all control planes in this host's verified peer set, even
	// outbound peers. Waiting declarations have no prepared route here.
	for _, name := range slices.Sorted(maps.Keys(t.Peers)) {
		if t.ControlPlanes[name] {
			records = append(records, apiRecord(t.Peers[name].Address))
		}
	}
	if len(records) < 2 {
		return nil
	}
	return records
}

// Limit migration to a recognized private control plane IP or an existing
// Chomage alias. A custom cluster URL or conflicting host entry must survive.
func reconcileAPIRecords(c instance.Config, docs map[string]object, owned map[string]bool) ([]object, error) {
	want := apiRecords(c.Tunnel)
	if len(want) == 0 {
		return nil, nil
	}
	conflict := errors.New("verify the Talos Kubernetes endpoint and static API host entries before enabling failover")
	cluster := docs["KubeClusterConfig"]
	if text(cluster, "clusterName") != c.Cluster.Name || !reflect.DeepEqual(docs["KubePrismConfig"], kind("KubePrismConfig", object{"port": 7445})) {
		return nil, conflict
	}
	if text(docs[""], "machine", "type") == "controlplane" && (c.Cluster.Trust.ServiceAccountIssuer == "" ||
		text(docs["KubeServiceAccountConfig"], "issuer", "issuerURL") != c.Cluster.Trust.ServiceAccountIssuer) {
		return nil, errors.New("Kubernetes and Talos disagree on the service account issuer, verify all control plane configurations")
	}
	current := text(cluster, "endpoint")
	if current != privateAPIURL {
		if !slices.ContainsFunc(want, func(doc object) bool {
			return current == "https://"+text(doc, "name")+":6443"
		}) {
			return nil, conflict
		}
		cluster["endpoint"] = privateAPIURL
	}
	pool, err := netip.ParsePrefix(c.Tunnel.Subnet)
	if err != nil {
		return nil, conflict
	}
	for id, doc := range docs {
		if doc["kind"] != "StaticHostConfig" {
			continue
		}
		for _, raw := range list(doc, "hostnames") {
			name, _ := raw.(string)
			if !strings.EqualFold(strings.TrimSuffix(name, "."), privateAPIHost) {
				continue
			}
			ip, e := netip.ParseAddr(text(doc, "name"))
			if current != privateAPIURL || e != nil || !pool.Contains(ip) || !reflect.DeepEqual(doc, apiRecord(ip.String())) {
				return nil, conflict
			}
			owned[id] = true
		}
	}
	return want, nil
}
