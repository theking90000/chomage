package intent

import (
	"maps"
	"reflect"
	"testing"
)

func waitingWorkers(t *testing.T) Config {
	t.Helper()
	c := enrollment(t)
	n := Tunnel{Name: "backbone", Hub: "beacon", Endpoint: "192.0.2.10:51820", Subnet: "10.68.0.0/24"}
	var err error
	c.Tunnel, err = n.WithPeer("beacon", testTunnelKey(t, 1), "")
	if err != nil {
		t.Fatal(err)
	}
	c.Machines["west"] = Machine{Role: "worker", Address: "192.168.10.11"}
	c.Machines["arm"] = Machine{Role: "worker", Address: "192.168.10.12"}
	return c
}

func TestWaitingWorkersAreNotMembers(t *testing.T) {
	c := waitingWorkers(t)
	f, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	reread, err := f.Draft()
	if err != nil || !reflect.DeepEqual(reread, c) || !c.NeedsInstallation() || c.InstallTarget() != "arm" || c.NodeAddress("arm") != "" {
		t.Fatal("worker declaration changed the network or order", err)
	}
	if _, err := f.Compile(); err == nil || c.Validate() == nil || c.ValidateCredentials() != nil {
		t.Fatal("only the installer may handle the incomplete inventory")
	}
	active := c.Enrolled()
	if active.Validate() != nil || len(active.Machines) != 1 || active.NeedsInstallation() || active.InstallTarget() != "" {
		t.Fatal("failed to isolate existing cluster")
	}
	delete(active.Machines, "beacon")
	if len(c.Machines) != 3 {
		t.Fatal("mutated the desired inventory")
	}

	fresh := c
	network := *fresh.Tunnel
	network.Peers = nil
	fresh.Tunnel = &network
	fresh.Cluster.Trust = Trust{}
	if _, err := Split(fresh); err != nil || fresh.InstallTarget() != "beacon" || fresh.ValidateCredentials() == nil {
		t.Fatal("first boot must select the control plane", err)
	}
	c.Cluster.Trust.SystemUID = ""
	c.Cluster.Trust.Pending = Prepared
	if c.ValidateCredentials() != nil || c.InstallTarget() != "beacon" {
		t.Fatal("waiting declarations prevented first boot")
	}
	c.Machines["west"] = Machine{Role: "worker", Address: "192.168.10.12"}
	if c.ValidateCredentials() == nil {
		t.Fatal("duplicate waiting IP")
	}
}

func TestWorkerCheckpointPreservesClusterIdentity(t *testing.T) {
	c := waitingWorkers(t)
	m := c.Machines["beacon"]
	m.Role, m.Hostname, m.Address = "worker", "west", c.Machines["west"].Address
	m.Identity.UUID, m.Identity.MAC = "59e927e5-2450-46c9-8682-07af5d6e0fd9", "02:00:00:00:00:11"
	c.Machines["west"] = m
	if _, err := Split(c); err == nil {
		t.Fatal("lost worker peer was treated as a fresh declaration")
	}
	var err error
	c.Tunnel, err = c.Tunnel.WithPeer("west", testTunnelKey(t, 2), "203.0.113.11")
	if err != nil {
		t.Fatal(err)
	}
	c.Cluster.Trust.Joining = "west"
	for _, stage := range []string{Prepared, Booting, Installing} {
		c.Cluster.Trust.Pending = stage
		if c.ValidateCredentials() != nil || c.Validate() == nil || c.InstallTarget() != "west" || len(c.Enrolled().Machines) != 2 {
			t.Fatal("invalid pending worker projection", stage)
		}
		a, b, e := c.JoinNetworks()
		if e != nil || len(a.Machines) != 1 || len(b.Machines) != 2 || a.NodeAddress("west") != "" || b.NodeAddress("west") != "10.68.0.2" || a.Cluster.Trust != b.Cluster.Trust || b.Cluster.Trust.SystemUID != c.Cluster.Trust.SystemUID {
			t.Fatal("inconsistent old or new membership", e)
		}
		if ip, err := a.Tunnel.NextAddress(); err != nil || ip != b.NodeAddress("west") {
			t.Fatal("preview and allocation differ")
		}
		if c.Cluster.Trust.CanAdvance(Trust{Pending: StartingEtcd}) || c.Cluster.Trust.CanAdvance(a.Cluster.Trust) != (stage == Installing) {
			t.Fatal("wrong worker transition")
		}
	}
	for _, alter := range []func(*Config){
		func(x *Config) { x.Cluster.Trust.Joining = "beacon" },
		func(x *Config) { x.Cluster.Trust.Joining = "arm" },
		func(x *Config) { x.Cluster.Trust.Joining = "" },
		func(x *Config) { x.Cluster.Trust.Pending = StartingEtcd },
		func(x *Config) { x.Cluster.Trust.Pending = "" },
		func(x *Config) { x.Cluster.Trust.SystemUID = "" },
		func(x *Config) { x.Tunnel = nil },
	} {
		x := c
		alter(&x)
		if _, e := Split(x); e == nil || x.ValidateCredentials() == nil {
			t.Fatal("accepted a mismatched checkpoint")
		}
	}
	for _, ip := range []string{"", "10.0.0.4", "::1", "100.64.0.2", "203.0.113.1/32", "0.1.1.1", "255.255.255.255", "240.0.0.2"} {
		bad := *c.Tunnel
		bad.Peers = maps.Clone(c.Tunnel.Peers)
		p := bad.Peers["west"]
		p.Source = ip
		bad.Peers["west"] = p
		x := c
		x.Tunnel = &bad
		if x.ValidateCredentials() == nil {
			t.Fatal("invalid public transport source", ip)
		}
	}
}
