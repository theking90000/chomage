package maintenance

import (
	"bytes"
	"errors"
	"net/netip"
	"os/exec"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/networking"
)

const (
	boundUID = "e5182f73-305f-434e-aab3-f4588702e271"
	workerIP = "192.168.10.11"
	workerID = "59e927e5-2450-46c9-8682-07af5d6e0fd9"
)

func tunnelRequest(t *testing.T, join bool) (intent.Config, string) {
	t.Helper()
	c, pin := request(t)
	add := func(n intent.Tunnel, name, source string, seed byte) {
		key, err := networking.PublicKey(bytes.Repeat([]byte{seed}, 32))
		if err != nil {
			t.Fatal(err)
		}
		c.Tunnel, err = n.WithPeer(name, key, source)
		if err != nil {
			t.Fatal(err)
		}
	}
	n := intent.Tunnel{Name: "backbone", Hub: "beacon", Endpoint: "203.0.113.8:51920", Subnet: "10.68.0.0/24"}
	add(n, "beacon", "", 0x42)
	// This worker is first alphabetically and must never be selected.
	c.Machines["ahead"] = intent.Machine{Role: "worker", Address: "192.168.10.12"}
	c.Machines["west"] = intent.Machine{Role: "worker", Address: workerIP}
	if join {
		pin = syntheticPin("west")
		w := c.Machines["west"]
		w.Hostname, w.Arch, w.Firmware = "worker-host", "arm64", "uefi"
		w.Provisioning = &intent.Provisioning{User: "debian", HostKey: syntheticHostKey(t, 8), Link: "eth0", AdminIPv4: "198.51.100.41/32"}
		w.Identity = intent.Identity{UUID: workerID, MAC: "02:00:00:00:00:11", Disk: "/dev/vdb", Bytes: 64 << 30}
		c.Machines["west"] = w
		add(*c.Tunnel, "west", "203.0.113.11", 0x61)
		c.Cluster.Trust.SystemUID, c.Cluster.Trust.Joining = boundUID, "west"
	}
	if err := c.ValidateCredentials(); err != nil {
		t.Fatal(err)
	}
	return c, pin
}

func workerFixture(t *testing.T, pin string) *scripted {
	t.Helper()
	s := fixture(t, pin)
	s.host = workerIP
	worker := strings.NewReplacer(
		address, workerIP, "192.0.2.1", "192.168.10.1", "amd64", "arm64", "ens3", "eth0",
		admin, "198.51.100.41/32", strings.ToUpper(uuid), workerID, "02:00:00:00:00:10", "02:00:00:00:00:11",
		"vda", "vdb", "42949672960", "68719476736",
	)
	for k, v := range s.output {
		s.output[k] = worker.Replace(v)
	}
	return s
}

func verifyJoin(c intent.Config, installer string, raw []byte) error {
	r, err := artifacts.Select(c.Cluster.Talos, "arm64")
	if err != nil || r.Installer != installer || string(raw) != private || c.Cluster.Trust.SystemUID != boundUID ||
		c.InstallTarget() != "west" || c.Cluster.Trust.Joining != "west" || !c.Machines["ahead"].NeedsDiscovery() || c.Machines["ahead"].Address == "" {
		return errors.New(private)
	}
	return nil
}

func TestMaintenanceUsesOnlyCheckpointedMachine(t *testing.T) {
	for _, tc := range []struct {
		name  string
		join  bool
		make  func(*testing.T, string) *scripted
		check verifyConfig
	}{
		{"beacon", false, fixture, verify},
		{"west", true, workerFixture, verifyJoin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, pin := tunnelRequest(t, tc.join)
			m := c.Machines[tc.name]
			c.Cluster.Trust.Pending = intent.Booting
			s := tc.make(t, pin)
			f, err := inspect(t.Context(), c, pin, s.factory)
			if err != nil || f.Name != tc.name || f.Address != m.Address || f.Identity != m.Identity || f.Arch != m.Arch ||
				f.Link != m.Provisioning.Link || f.AdminIPv4 != m.Provisioning.AdminIPv4 || s.writes != 0 {
				t.Fatal("wrong inspection target", err)
			}
			s = tc.make(t, pin)
			approval := s.approve(f)
			if err := apply(t.Context(), c, pin, []byte(private), s.factory, tc.check, approval); !errors.Is(err, ErrRequest) {
				t.Fatal("booting checkpoint allowed installation", err)
			}
			c.Cluster.Trust.Pending = intent.Installing
			if err := apply(t.Context(), c, pin, []byte(private), s.factory, verifyPayload, approval); !errors.Is(err, ErrConfiguration) ||
				len(s.read) != 0 || s.writes != 0 {
				t.Fatal("malformed payload reached the network", err)
			}
			if err := apply(t.Context(), c, pin, []byte(private), s.factory, tc.check, approval); err != nil || s.writes != 1 {
				t.Fatal("failed to dispatch to the enrolled target exactly once", err)
			}
		})
	}
}

func TestJoiningWorkerAlongsideExistingWorkerNeverRetries(t *testing.T) {
	c, pin := tunnelRequest(t, true)
	// The earlier worker shares a NAT source with the joining worker.
	east := c.Machines["west"]
	east.Hostname, east.Address = "existing", "192.168.10.13"
	east.Identity.UUID, east.Identity.MAC = "d31144c2-9751-4306-bd36-bd38e32393b0", "02:00:00:00:00:13"
	c.Machines["east"] = east
	key, err := networking.PublicKey(bytes.Repeat([]byte{0x71}, 32))
	if err != nil {
		t.Fatal(err)
	}
	c.Tunnel, err = c.Tunnel.WithPeer("east", key, c.Tunnel.Peers["west"].Source)
	if err != nil {
		t.Fatal(err)
	}
	s := workerFixture(t, pin)
	approval := s.review(c)
	s.override = func(key string, n int, out string) (string, string, error) {
		if key == "apply-config" {
			return "", private, errors.New(private)
		}
		return out, "", nil
	}
	err = apply(t.Context(), c, pin, []byte(private), s.factory, verifyJoin, approval)
	if !errors.Is(err, ErrApplyUnconfirmed) || strings.Contains(err.Error(), private) || s.writes != 1 {
		t.Fatal("uncertain worker installation retried or misdirected", err)
	}
}

// Generate both roles from the same ephemeral cluster authority. Only the
// offline generator is real. All maintenance commands use an in-memory fake.
func TestNativeMaintenancePayloadsCannotSwapRoles(t *testing.T) {
	if _, err := exec.LookPath("talosctl"); err != nil || testing.Short() {
		t.Skip("requires local talosctl v1.14.8 for synthetic generation")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hub, hubPin := tunnelRequest(t, false)
	worker, workerPin := tunnelRequest(t, true)
	secrets, err := talosconfig.NewSecrets(t.Context(), hub.Cluster.Talos)
	check(err)
	defer clear(secrets)
	trust, tc, kc, err := talosconfig.InitialClients(t.Context(), talosconfig.Request{
		Name: hub.Cluster.Name, Role: "controlplane", Endpoint: netip.MustParseAddr(address),
		TalosVersion: hub.Cluster.Talos, KubernetesVersion: hub.Cluster.Kubernetes, Secrets: secrets,
	})
	clear(tc)
	clear(kc)
	check(err)
	trust.Pending = intent.Installing
	hub.Cluster.Trust = trust
	trust.SystemUID, trust.Joining = boundUID, "west"
	worker.Cluster.Trust = trust
	h, err := talosconfig.InstallationRequest(hub, bytes.Repeat([]byte{0x42}, 32))
	check(err)
	defer clear(h.NetworkPatch)
	w, err := talosconfig.WorkerRequest(worker, bytes.Repeat([]byte{0x61}, 32))
	check(err)
	defer clear(w.NetworkPatch)
	h.Secrets, w.Secrets = secrets, secrets
	hubConfig, err := talosconfig.Generate(t.Context(), h)
	check(err)
	defer clear(hubConfig)
	workerConfig, err := talosconfig.Generate(t.Context(), w)
	check(err)
	defer clear(workerConfig)
	for _, tt := range []struct {
		c              intent.Config
		cli            *scripted
		payload, wrong []byte
	}{
		{hub, fixture(t, hubPin), hubConfig, workerConfig},
		{worker, workerFixture(t, workerPin), workerConfig, hubConfig},
	} {
		s := tt.cli
		approval := s.review(tt.c)
		s.payload = tt.payload
		if err := apply(t.Context(), tt.c, s.pin, tt.wrong, s.factory, verifyPayload, approval); !errors.Is(err, ErrConfiguration) ||
			len(s.read) != 0 || s.writes != 0 {
			t.Fatal("misdirected configuration reached a maintenance operation", err)
		}
		if err := apply(t.Context(), tt.c, s.pin, tt.payload, s.factory, verifyPayload, approval); err != nil || s.writes != 1 {
			t.Fatal("correct configuration failed for", tt.c.InstallTarget(), err)
		}
	}
}

func TestWorkerCheckpointRequiredBeforeMaintenance(t *testing.T) {
	deny := func() (command, error) { t.Fatal("selected CLI for an invalid target"); return nil, nil }
	for name, alter := range map[string]func(*intent.Config){
		"missing binding":           func(c *intent.Config) { c.Cluster.Trust.SystemUID = "" },
		"missing join":              func(c *intent.Config) { c.Cluster.Trust.Joining = "" },
		"hub":                       func(c *intent.Config) { c.Cluster.Trust.Joining = "beacon" },
		"waiting":                   func(c *intent.Config) { c.Cluster.Trust.Joining = "ahead" },
		"prepared":                  func(c *intent.Config) { c.Cluster.Trust.Pending = intent.Prepared },
		"etcd":                      func(c *intent.Config) { c.Cluster.Trust.Pending = intent.StartingEtcd },
		"completed":                 func(c *intent.Config) { c.Cluster.Trust.Pending, c.Cluster.Trust.Joining = "", "" },
		"missing network":           func(c *intent.Config) { c.Tunnel = nil },
		"missing worker assignment": func(c *intent.Config) { delete(c.Tunnel.Peers, "west") },
		"missing hub assignment":    func(c *intent.Config) { delete(c.Tunnel.Peers, "beacon") },
		"missing hub uplink": func(c *intent.Config) {
			m := c.Machines["beacon"]
			m.Provisioning = nil
			c.Machines["beacon"] = m
		},
		"missing source": func(c *intent.Config) {
			p := c.Tunnel.Peers["west"]
			p.Source = ""
			c.Tunnel.Peers["west"] = p
		},
		"missing SSH pin":   func(c *intent.Config) { c.Machines["west"].Provisioning.HostKey = "" },
		"trusted interface": func(c *intent.Config) { c.Machines["west"].Provisioning.Link = "kubespan" },
		"tunnel interface":  func(c *intent.Config) { c.Machines["west"].Provisioning.Link = "wg0" },
		"conflicting queue": func(c *intent.Config) { c.Machines["ahead"] = intent.Machine{Role: "worker", Address: workerIP} },
	} {
		t.Run(name, func(t *testing.T) {
			c, pin := tunnelRequest(t, true)
			approval := workerFixture(t, pin).review(c)
			alter(&c)
			if f, err := inspect(t.Context(), c, pin, deny); !errors.Is(err, ErrRequest) || f != (Facts{}) {
				t.Fatal("invalid inspection target", err)
			}
			if err := apply(t.Context(), c, pin, []byte(private), deny, verifyJoin, approval); !errors.Is(err, ErrRequest) {
				t.Fatal("invalid installation target", err)
			}
		})
	}
}

func TestWorkerRejectsEvidenceFromHub(t *testing.T) {
	c, pin := tunnelRequest(t, true)
	for _, tc := range []struct{ kind, before, after string }{
		{"version", `"version":`, `"metadata":{"hostname":"192.0.2.10"},"version":`},
		{status, workerIP, address},
		{systemInfo, workerID, uuid},
		{links, "02:00:00:00:00:11", "02:00:00:00:00:10"},
		{chains, "198.51.100.41/32", admin},
		{disks, "68719476736", "42949672960"},
	} {
		s := workerFixture(t, pin)
		approval := s.review(c)
		if !strings.Contains(s.output[tc.kind], tc.before) {
			t.Fatal("ineffective fixture", tc.kind)
		}
		s.output[tc.kind] = strings.Replace(s.output[tc.kind], tc.before, tc.after, 1)
		err := apply(t.Context(), c, pin, []byte(private), s.factory, verifyJoin, approval)
		if err == nil || errors.Is(err, ErrConfiguration) || s.writes != 0 {
			t.Fatal("hub evidence accepted during worker installation", tc.kind, err)
		}
	}
}
