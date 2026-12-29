package talos

import (
	"net/netip"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/resources/network"
)

func TestMaintenanceAddressMethod(t *testing.T) {
	prefix := netip.MustParsePrefix("192.0.2.3/24")
	for _, tc := range []struct {
		name  string
		layer network.ConfigLayer
		want  string
	}{
		{"uplink0", network.ConfigMachineConfiguration, "static"},
		{"ens3", network.ConfigOperator, "dhcp"},
		{"other", network.ConfigMachineConfiguration, ""},
		{"", network.ConfigOperator, ""},
	} {
		o := Observation{Links: map[string]Link{"ens3": {Index: 2, Alias: "uplink0"}}, Addresses: []Address{
			{Link: "ens3", Index: 2, Prefix: prefix},
			{Link: "ens3", Index: 2, Prefix: netip.MustParsePrefix("192.0.2.4/24")},
			{Link: "wg0", Index: 3, Prefix: prefix},
		}}
		o.matchAddressSpec(&network.AddressSpecSpec{LinkName: tc.name, Address: prefix, ConfigLayer: tc.layer})
		if o.Addresses[0].Method != tc.want || o.Addresses[1].Method != "" || o.Addresses[2].Method != "" {
			t.Errorf("%q: unexpected address methods: %+v", tc.name, o.Addresses)
		}
	}
}
