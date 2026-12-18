package profile

import (
	"bytes"
	"encoding/base64"
	"maps"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
)

func TestDesiredWorkerSubset(t *testing.T) {
	f, first, old, _ := nativeDesired(t, "", true)
	c := first
	c.Machines = maps.Clone(first.Machines)
	c.Machines["arm"] = intent.Machine{Role: "worker", Address: "192.168.10.11"}
	c.Machines["west"] = intent.Machine{Role: "worker", Address: "192.168.10.12"}
	root := desiredCopy(t, c, old)
	s, err := OpenDesired(t.Context(), root, c)
	must(t, err)
	defer s.Close()
	before := capture(t, root, f.profile)
	next, ring, err := s.Intent(t.Context(), c)
	must(t, err)
	if !preserved(old, ring) || len(ring) != len(old)+2 || c.NodeAddress("arm") != "" || next.NodeAddress("arm") != "10.68.0.2" || next.NodeAddress("west") != "10.68.0.3" ||
		next.Tunnel.Peers["cp"] != first.Tunnel.Peers["cp"] || *next.Tunnel.Operator != *first.Tunnel.Operator {
		t.Fatal("worker assignment changed existing keys or leases")
	}
	assertSame(t, before, root, f.profile)
	published := desiredCopy(t, next, ring)
	must(t, s.Verify(published, next))
	runtime := first
	runtime.Cluster.Trust, err = s.Pins(next)
	must(t, err)
	runtime.Cluster.Trust.Pending = intent.Installing
	hub, err := s.MachineConfig(t.Context(), runtime)
	must(t, err)
	clear(hub)
	runtime.Machines = maps.Clone(first.Machines)
	worker := runtime.Machines["cp"]
	worker.Hostname, worker.Address, worker.Role = "arm", "192.168.10.11", "worker"
	worker.Arch, worker.Firmware = "arm64", "uefi"
	worker.Identity.UUID, worker.Identity.MAC = "59e927e5-2450-46c9-8682-07af5d6e0fd9", "02:00:00:00:00:11"
	p := *worker.Provisioning
	p.Port, p.AdminIPv4 = 22, "192.168.10.1/32"
	worker.Provisioning = &p
	runtime.Machines["arm"] = worker
	net := *next.Tunnel
	net.Peers = maps.Clone(net.Peers)
	delete(net.Peers, "west")
	runtime.Tunnel = &net
	runtime.Cluster.Trust.SystemUID = "9ccf66eb-8197-495a-8a46-41edefb7b17e"
	runtime.Cluster.Trust.Joining, runtime.Cluster.Trust.Pending = "arm", intent.Prepared
	bad := runtime
	network := *runtime.Tunnel
	network.Peers = maps.Clone(network.Peers)
	network.Peers["arm"] = next.Tunnel.Peers["west"]
	bad.Tunnel = &network
	if s.matches(bad) {
		t.Fatal("accepted a different waiting worker's address and key")
	}
	if _, e := s.PeerChange(t.Context(), bad, "cp"); e == nil {
		t.Fatal("released credentials for an unapproved network")
	}
	if _, e := s.PeerChange(t.Context(), runtime, "arm"); e == nil {
		t.Fatal("released a host change for a joining worker")
	}
	change, err := s.PeerChange(t.Context(), runtime, "cp")
	must(t, err)
	defer clear(change.Payload)
	digest, err := talosconfig.ConfigDigest(change.Payload)
	must(t, err)
	if digest != change.Desired || digest == change.Previous {
		t.Fatal("wrong authenticated peer change")
	}
	runtime.Cluster.Trust.Pending = intent.Installing
	raw, err := s.MachineConfig(t.Context(), runtime)
	must(t, err)
	defer clear(raw)
	rel, err := artifacts.Select(c.Cluster.Talos, worker.Arch)
	must(t, err)
	must(t, talosconfig.VerifyWorker(runtime, rel.Installer, raw))
	keys, err := tunnelKeys(next, s.files)
	must(t, err)
	defer wipe(keys)
	guest, err := s.tunnelKey(runtime, "arm")
	must(t, err)
	defer clear(guest)
	for _, key := range keys {
		value := []byte(base64.StdEncoding.EncodeToString(key))
		if bytes.Contains(raw, value) != bytes.Equal(key, guest) {
			t.Fatal("wrong private key in worker configuration")
		}
	}
	must(t, s.Verify(published, runtime))
}
