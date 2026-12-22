package talosconfig

import (
	"errors"
	"net/netip"
	"reflect"
	"slices"

	"github.com/siderolabs/talos/pkg/machinery/constants"

	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

// Explicit grants are additive. Keep the two reserved rules independent of
// the inferred node, pod and recovery rules, including during revocation.
var clusterAPIs = []struct {
	name string
	port int
}{
	{networkingapi.KubernetesAPI, constants.DefaultControlPlanePort},
	{networkingapi.TalosAPI, constants.ApidPort},
}

// ChangedClusterAPIs summarizes a verified network edit without exposing
// peer addresses or machine configuration. Several grants can share a rule.
func ChangedClusterAPIs(current, proposed []byte) ([]string, error) {
	before, err := configDocuments(current)
	if err != nil {
		return nil, err
	}
	after, err := configDocuments(proposed)
	if err != nil {
		return nil, err
	}
	var changed []string
	for _, api := range clusterAPIs {
		id := "NetworkRuleConfig/chomage-access-" + api.name
		if !reflect.DeepEqual(before[id], after[id]) {
			changed = append(changed, api.name)
		}
	}
	return changed, nil
}

func accessRule(api string, port int, hosts []string) object {
	var ingress []any
	for _, host := range hosts {
		ingress = append(ingress, object{"subnet": host})
	}
	return kind("NetworkRuleConfig", object{"name": "chomage-access-" + api,
		"portSelector": object{"protocol": "tcp", "ports": []any{port}}, "ingress": ingress})
}

func clusterAccessRules(c instance.Config, host string) []object {
	if c.Machines[host].Role != "controlplane" || c.Tunnel == nil {
		return nil
	}
	var rules []object
	for _, api := range clusterAPIs {
		var hosts []string
		for _, grant := range c.ClusterAccess {
			if !slices.Contains(grant.APIs, api.name) {
				continue
			}
			m := c.NetworkMembers[grant.NetworkMember]
			// A waiting machine has no enrolled peer yet. Kubernetes access
			// for enrolled nodes is already implied by ClusterMember.
			if c.Tunnel.External[m.Address] == "" {
				if api.name == networkingapi.KubernetesAPI || m.Machine == host || c.Tunnel.Peers[m.Machine].Address != m.Address {
					continue
				}
			}
			hosts = append(hosts, m.Address+"/32")
		}
		if len(hosts) > 0 {
			slices.Sort(hosts)
			rules = append(rules, accessRule(api.name, api.port, slices.Compact(hosts)))
		}
	}
	return rules
}

// A name collision is insufficient evidence of ownership. A removed
// NetworkMember may no longer be present, so verify the old rule's shape.
func ownedAccessRules(docs map[string]object, owned map[string]bool) error {
	for _, api := range clusterAPIs {
		id := "NetworkRuleConfig/chomage-access-" + api.name
		doc := docs[id]
		if doc == nil {
			continue
		}
		var hosts []string
		for _, entry := range members(doc, "ingress") {
			host := text(entry, "subnet")
			p, err := netip.ParsePrefix(host)
			if err != nil || p.Bits() != 32 || !p.Addr().Is4() || !p.Addr().IsPrivate() {
				return errors.New("unexpected source in " + id)
			}
			hosts = append(hosts, host)
		}
		if len(hosts) == 0 || !reflect.DeepEqual(doc, accessRule(api.name, api.port, hosts)) {
			return errors.New("refusing to overwrite an unrecognized " + id)
		}
		owned[id] = true
	}
	return nil
}
