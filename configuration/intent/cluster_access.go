package intent

import (
	"fmt"
	"net/netip"

	"github.com/theking90000/chomage/applications/networking/api"
)

func (c Config) validateClusterAccess() error {
	network := c.Cluster.Network
	for name, grant := range c.ClusterAccess {
		member, ok := c.NetworkMembers[grant.NetworkMember]
		if !Name(name) || grant.Cluster != c.Cluster.Name {
			return fmt.Errorf("ClusterAccess %s must reference Cluster %s", name, c.Cluster.Name)
		}
		if !ok || member.Network != network || network == "" || c.Tunnel != nil && c.Tunnel.Name != network {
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
