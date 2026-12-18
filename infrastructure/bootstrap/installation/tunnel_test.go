package installation

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/debian"
)

func declareTunnel(t *testing.T, d *drill) ([]byte, []byte) {
	t.Helper()
	raw := exampleYAML(t, "tunnel")
	// Keep the UDP address different from both the enrollment address and
	// the future Kubernetes address, as with a port-forwarded hub.
	raw = bytes.Replace(raw, []byte("192.0.2.10:"), []byte("203.0.113.29:"), 1)
	return declare(t, d, "---\n"+string(raw))
}

func TestTunnelEnrollmentAndRestart(t *testing.T) {
	d := simulate(t)
	prefix, suffix := declareTunnel(t, d)
	original := d.current
	d.ui = answers("", "provider", "enroll beacon", "")
	var transcript bytes.Buffer
	d.ui.out = &transcript
	if _, err := d.run(t.Context()); !errors.Is(err, errCancelled) || len(d.effects) > 0 || d.current.Cluster.Trust.Pending != intent.Prepared {
		t.Fatal("failed to stop after enrollment", err)
	}
	if original.Tunnel.Peers != nil || d.current.NodeAddress("beacon") != "10.68.0.1" || d.current.Machines["beacon"].Address != "192.0.2.10" {
		t.Fatal("mixed controlplane addresses")
	}
	for _, want := range []string{"203.0.113.29:51820", "10.68.0.1", "192.0.2.10", "encrypted Key resources"} {
		if !strings.Contains(transcript.String(), want) {
			t.Fatal("missing review field", want)
		}
	}
	peer := d.current.Tunnel.Peers["beacon"]
	if !intent.TunnelKey(peer.PublicKey) {
		t.Fatal("missing public tunnel identity")
	}
	d.restart(t, answers("boot beacon", "console", "erase beacon /dev/vda", "initialize synthetic", "bind synthetic"))
	_, err := d.run(t.Context())
	must(t, err)
	d.checkResult(t, false)
	files, err := intent.ReadFiles(d.git.checkout.Directory())
	must(t, err)
	path, err := files.Lookup("Tunnel", "backbone")
	must(t, err)
	if path != declaredPath || len(files) != 2 || !bytes.HasPrefix(files[path], prefix) || !bytes.HasSuffix(files[path], suffix) ||
		bytes.Contains(files[path], []byte("privateKey:")) || d.current.Tunnel.Peers["beacon"] != peer {
		t.Fatal("lost tunnel or neighboring resource")
	}
}

func TestTunnelRejectsConflictingUplinkBeforeEnrollment(t *testing.T) {
	d := simulate(t)
	declareTunnel(t, d)
	d.ui = answers("", "provider", "enroll beacon", "boot beacon")
	inspect := d.ops.inspect
	d.ops.inspect = func(ctx context.Context, target debian.Target, private []byte) (debian.Facts, error) {
		f, e := inspect(ctx, target, private)
		f.Link.Routes = append(f.Link.Routes, debian.Route{Destination: "10.68.0.0/16"})
		return f, e
	}
	if _, err := d.run(t.Context()); !errors.Is(err, errOverlap) || len(d.effects) > 0 || d.remote.writes != 0 {
		t.Fatal("conflict with physical network not caught before enrollment", err)
	}
	for _, gateway := range []string{"10.68.0.1", "10.105.0.1", "10.244.0.8", "invalid"} {
		if verifyUplink(d.current, "192.0.2.10", 32, gateway, nil) == nil {
			t.Fatal("accepted gateway", gateway)
		}
	}
}

func TestTunnelChecksPhysicalRoutesAndMTU(t *testing.T) {
	c := intent.Config{Tunnel: &intent.Tunnel{Hub: "beacon", Subnet: "10.68.0.0/24"}, Machines: map[string]intent.Machine{"beacon": {Address: "10.2.0.1"}}}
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
