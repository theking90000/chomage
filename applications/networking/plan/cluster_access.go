package networkplan

import (
	"fmt"
	"maps"
	"net/netip"
	"slices"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/api"
)

func (c Inputs) ValidateClusterAccess(cluster string, tunnel *ResolvedNetwork, grants map[string]networkingapi.ClusterAccess) error {
	network := c.Management
	for _, name := range slices.Sorted(maps.Keys(grants)) {
		grant := grants[name]
		member, ok := c.Members[grant.NetworkMember]
		if !coreapi.Name(name) || grant.Cluster != cluster {
			return fmt.Errorf("ClusterAccess %s must reference Cluster %s", name, cluster)
		}
		if !ok || member.Network != network || network == "" || tunnel != nil && tunnel.Name != network {
			return fmt.Errorf("ClusterAccess %s needs a NetworkMember on its management network", name)
		}
		ip, err := netip.ParseAddr(member.Address)
		if err != nil || !ip.Is4() || !ip.IsPrivate() {
			return fmt.Errorf("ClusterAccess %s needs a private member address", name)
		}
		if len(grant.APIs) == 0 {
			return fmt.Errorf("ClusterAccess %s needs at least one API", name)
		}
		seen := map[string]bool{}
		for _, api := range grant.APIs {
			if (api != networkingapi.KubernetesAPI && api != networkingapi.TalosAPI) || seen[api] {
				return fmt.Errorf("ClusterAccess %s accepts kubernetes and talos once each", name)
			}
			seen[api] = true
		}
	}
	return nil
}
