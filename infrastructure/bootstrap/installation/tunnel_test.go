package installation

import (
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/machines/debian"
)

func TestTunnelChecksPhysicalRoutesAndMTU(t *testing.T) {
	c := instance.Config{Tunnel: &networkplan.ResolvedNetwork{Hub: "beacon", Subnet: "10.68.0.0/24"}, Machines: map[string]coreapi.Machine{"beacon": {Address: "10.2.0.1"}}}
	link := debian.Link{Address: "10.2.0.1", PrefixLength: 32, Gateway: "10.2.0.2", MTU: 1480, Routes: []debian.Route{
		{Destination: "0.0.0.0/0", Gateway: "10.2.0.2"},
		{Destination: "10.2.0.2/32"},
		{Destination: "::/0", Gateway: "fe80::1"},
	}}
	must(t, verifyDebianUplink(c, link))
	for name, edit := range map[string]func(l *debian.Link){
		"physical subnet": func(l *debian.Link) { l.PrefixLength = 8 },
		"pod route":       func(l *debian.Link) { l.Routes[1].Destination = "10.244.3.0/24" },
		"service route":   func(l *debian.Link) { l.Routes[1].Destination = "10.96.0.0/11" },
		"next hop":        func(l *debian.Link) { l.Routes[1].Gateway = "10.244.0.1" },
		"source":          func(l *debian.Link) { l.Routes[1].Source = "10.96.0.9" },
		"short MTU":       func(l *debian.Link) { l.MTU = 1479 },
		"missing MTU":     func(l *debian.Link) { l.MTU = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			other := link
			other.Routes = append([]debian.Route(nil), link.Routes...)
			edit(&other)
			if verifyDebianUplink(c, other) == nil {
				t.Fatal("accepted conflicting uplink")
			}
		})
	}
}
