package installation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/internal/review"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/machines/debian"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/infrastructure/machines/peering"
	"github.com/theking90000/chomage/infrastructure/networking"
)

func TestReplacementRequiresTwoSurvivors(t *testing.T) {
	const third = "78591405-c5b9-453b-a553-186dc2b343a5"
	c := instance.Config{Tunnel: &networkplan.ResolvedNetwork{Hub: "b"}, Machines: map[string]coreapi.Machine{
		"a": {Role: "controlplane"}, "b": {Role: "controlplane"}, "c": {Role: "controlplane"},
	}}
	r := replacement{
		live: observe.Membership{UID: systemUID, Nodes: map[string]string{"a": debianID, "b": installedID, "c": third}},
		node: observe.FailedNode{Host: "a", UID: "78591406-c5b9-453b-a553-186dc2b343a5", UUID: debianID, Revision: "12"},
		health: observe.Health{
			Voters: map[string]uint64{"a": 1, "b": 2, "c": 3}, Leader: 2,
			Healthy: map[string]bool{"b": true, "c": true}, Reachable: map[string]bool{},
			UUIDs: map[string]string{"b": installedID, "c": third},
		},
	}
	must(t, r.safe(c, "a"))
	r.health.Reachable["a"] = true
	if r.safe(c, "a") == nil {
		t.Fatal("accepted a returning member")
	}
	delete(r.health.Reachable, "a")
	delete(r.health.Voters, "a")
	must(t, r.safe(c, "a")) // resume after verified removal
	r.health.Healthy["c"] = false
	if r.safe(c, "a") == nil {
		t.Fatal("accepted a second failure")
	}
	r.health.Healthy["c"] = true
	r.health.UUIDs["c"] = debianID
	if r.safe(c, "a") == nil {
		t.Fatal("accepted a different surviving machine")
	}
}

// Generate real installation material from one ephemeral set of cluster signers.
type recoveryKeys struct {
	Credentials
	secrets []byte
}

func (k recoveryKeys) MachineSSH() []byte { return nil }

func (k recoveryKeys) MachineConfig(ctx context.Context, c instance.Config) ([]byte, error) {
	r, err := talosconfig.InstallationRequest(c, bytes.Repeat([]byte{3}, 32))
	if err != nil {
		return nil, err
	}
	defer clear(r.NetworkPatch)
	r.Secrets = k.secrets
	return talosconfig.Generate(ctx, r)
}

func TestReplacementRecovery(t *testing.T) {
	c := installedPlatform(t)
	fresh := machine(t)
	const old = "78591405-c5b9-453b-a553-186dc2b343a5"
	const uid = "78591406-c5b9-453b-a553-186dc2b343a5"
	const issuer = "https://10.68.0.1:6443"
	c.Tunnel.ControlPlanes = map[string]bool{"beacon": true, "east": true, "west": true}
	survivors := map[string]coreapi.Machine{}
	for j, name := range []string{"east", "west"} {
		m := fresh
		m.Hostname, m.Address = name, fmt.Sprintf("192.0.2.%d", 11+j)
		m.Provisioning, m.ObservedLink = nil, "ens3"
		m.Identity.UUID, m.Identity.MAC = []string{debianID, installedID}[j], fmt.Sprintf("02:00:00:00:00:%d", 11+j)
		survivors[name] = m
		c.Machines[name] = coreapi.Machine{Role: "controlplane"}
		pub, err := networking.PublicKey(bytes.Repeat([]byte{byte(j + 4)}, 32))
		must(t, err)
		ip := fmt.Sprintf("10.68.0.%d", 2+j)
		c.Tunnel.Peers[name] = networkplan.WireGuardPeer{PublicKey: pub, Address: ip}
		c.Tunnel.Members[ip] = networkingapi.NetworkMember{Machine: name, Address: ip, Endpoint: m.Address + ":51820"}
	}
	// The original gateway is fenced. Recovery runs through east.
	c.Tunnel.DefaultEndpoint = c.Tunnel.Endpoint
	c.Tunnel.Hub, c.Tunnel.Endpoint = "east", "192.0.2.11:51820"
	secret, err := talosconfig.NewSecrets(t.Context(), c.Cluster.Talos)
	must(t, err)
	defer clear(secret)
	pins, tc, kc, err := talosconfig.InitialClients(t.Context(), talosconfig.Request{
		Name: c.Cluster.Name, TalosVersion: c.Cluster.Talos, KubernetesVersion: c.Cluster.Kubernetes,
		Role: "controlplane", Endpoint: netip.MustParseAddr(c.NodeAddress("east")), NodeCount: 3, Secrets: secret,
	})
	must(t, err)
	clear(tc)
	clear(kc)
	c.Cluster.Trust = pins
	pins.SystemUID, pins.ServiceAccountIssuer = systemUID, issuer
	facts := debian.Facts{
		OSID: "debian", Version: "13", Hypervisor: "kvm", Arch: fresh.Arch, Firmware: fresh.Firmware, Identity: fresh.Identity,
		SSHHostKey: fresh.Provisioning.HostKey, SSHUser: "debian", SSHPort: 22, SSHPeerIPv4: "198.51.100.40",
		BootID: "78591408-c5b9-453b-a553-186dc2b343a5", HandoffGuard: "clear", BootIdle: true,
		MemoryBytes: 2 << 30, AvailableBytes: 1 << 30, KexecConfigured: true, KexecFileConfigured: true, Lockdown: "none", SecureBoot: "not-applicable",
		RootPartition: "/dev/vda1", PartitionTable: "dos", Partitions: []debian.Partition{{Path: "/dev/vda1", Type: "0x83", Mountpoints: []string{"/"}}},
		Link: debian.Link{Name: "ens3", Address: fresh.Address, MAC: fresh.Identity.MAC, MTU: 1500, PrefixLength: 24, Gateway: "192.0.2.1",
			Routes: []debian.Route{{Destination: "0.0.0.0/0", Gateway: "192.0.2.1"}}},
	}

	t.Run("pinned hardware with first-use SSH key", func(t *testing.T) {
		desired := c
		desired.Machines = maps.Clone(c.Machines)
		desired.Machines["beacon"] = coreapi.Machine{
			Role: "controlplane", Identity: fresh.Identity, Arch: fresh.Arch, Firmware: fresh.Firmware,
			Provisioning: &coreapi.Provisioning{Address: fresh.Address},
		}
		i := installer{desired: desired, keys: recoveryKeys{}, verify: func(ctx context.Context) error { return ctx.Err() }}
		i.ops.probe = offeredHost(t, fresh.Address, 22, facts.SSHHostKey)
		i.ops.host = func(context.Context, string, uint16, string) (string, error) { return facts.SSHHostKey, nil }
		i.ops.inspect = func(_ context.Context, target debian.Target, _ []byte) (debian.Facts, error) {
			if target.Identity != fresh.Identity || target.HostKey != facts.SSHHostKey {
				t.Fatal("SSH discovery lost the hardware or host key pin")
			}
			return facts, nil
		}
		got, err := i.discoverDebian(t.Context(), "beacon")
		must(t, err)
		if got.Hostname != "beacon" || got.Provisioning.HostKey != facts.SSHHostKey || desired.Machines["beacon"].Provisioning.HostKey != "" {
			t.Fatal("first-use host key must stay in the verified installation view")
		}
	})

	// Each remote write loses its reply. Some runs also stop before
	// readback or discover that the expected transition never happened.
	for _, tc := range []struct{ fault, refusal, writes string }{
		{fault: "lost replies"},
		{fault: "after voter"},
		{fault: "after node"},
		{fault: "after disk"},
		{"decline removal", "cancelled", ""},
		{"changed node", "evidence changed", ""},
		{"changed cluster", "evidence changed", ""},
		{"lost survivor", "two healthy voters", "voter"},
		{"voter remains", "etcd removal unconfirmed", "voter"},
		{"node remains", "Node retirement unconfirmed", "voter,node"},
		{"changed voter", "Node retirement unconfirmed", "voter,node"},
		{"changed hardware", "replacement hardware or SSH identity changed", "voter,node"},
		{"decline disk", "cancelled", "voter,node"},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			fault := tc.fault
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			live := observe.Membership{UID: systemUID, ServiceAccountIssuer: issuer, Nodes: map[string]string{"beacon": old, "east": debianID, "west": installedID}}
			voters := map[string]uint64{"beacon": 1, "east": 2, "west": 3}
			node := observe.FailedNode{Host: "beacon", UID: uid, UUID: old, Revision: "12"}
			hosts := maps.Clone(survivors)
			var prompts bytes.Buffer
			var writes []string
			ops := operations{}
			ops.replacement = func(ctx context.Context, _ instance.Config, _ *observe.Profiles, _ string) (replacement, error) {
				r := replacement{live: live, node: node}
				r.live.Nodes = maps.Clone(live.Nodes)
				r.health = observe.Health{Voters: maps.Clone(voters), Leader: 2, Healthy: map[string]bool{"east": true, "west": true}, UUIDs: maps.Clone(live.Nodes)}
				if voters["beacon"] == 0 && fault == "lost survivor" {
					r.health.Healthy["west"] = false
				}
				return r, ctx.Err()
			}
			ops.removeVoter = func(_ context.Context, current instance.Config, _ observe.Access, id uint64) error {
				if id != 1 || voters["beacon"] != id || current.Cluster.Trust.SystemUID != systemUID || !strings.Contains(prompts.String(), "permanently fenced") || !strings.Contains(prompts.String(), "backups are verified") {
					t.Fatal("wrong or unapproved removal")
				}
				writes = append(writes, "voter")
				if fault != "voter remains" {
					delete(voters, "beacon")
				}
				node.Revision = "13"
				if fault == "after voter" {
					cancel()
				}
				return context.DeadlineExceeded
			}
			ops.deleteNode = func(_ context.Context, _ observe.Access, host string, body []byte) error {
				var opt metav1.DeleteOptions
				must(t, json.Unmarshal(body, &opt))
				p := opt.Preconditions
				if voters["beacon"] != 0 || host != "beacon" || live.Nodes[host] != old || p == nil || p.UID == nil || *p.UID != uid || p.ResourceVersion == nil || *p.ResourceVersion != "13" {
					t.Fatal("wrong Node or stale delete preconditions")
				}
				writes = append(writes, "node")
				if fault != "node remains" {
					delete(live.Nodes, "beacon")
					node = observe.FailedNode{}
				}
				if fault == "changed voter" {
					voters["west"] = 99
				}
				if fault == "after node" {
					cancel()
				}
				return context.DeadlineExceeded
			}
			ops.machine = func(_ context.Context, _ instance.Config, _ *observe.Profiles, name string) (coreapi.Machine, error) {
				if m, ok := hosts[name]; ok {
					return m, nil
				}
				return coreapi.Machine{}, observe.ErrTalosUnavailable
			}
			ops.membership = func(context.Context, instance.Config, *observe.Profiles) (observe.Membership, error) {
				return live, nil
			}
			ops.probe = offeredHost(t, fresh.Address, 22, facts.SSHHostKey)
			ops.host = func(context.Context, string, uint16, string) (string, error) { return facts.SSHHostKey, nil }
			ops.inspect = func(context.Context, debian.Target, []byte) (debian.Facts, error) {
				found := facts
				if fault == "changed hardware" && live.Nodes["beacon"] == "" {
					found.Identity.UUID = old
				}
				return found, nil
			}
			ops.beforeJoin = func(_ context.Context, _ *installer, current instance.Config) (string, error) {
				if len(current.ControlPlanes()) != 2 || current.Cluster.Trust.SystemUID != systemUID || live.Nodes["beacon"] != "" || voters["beacon"] != 0 {
					t.Fatal("unsafe admission")
				}
				return "beacon", nil
			}
			ops.fetch = func(context.Context, artifacts.Release) (string, error) { return "", nil }
			ops.peers = func(context.Context, instance.Config, *observe.Profiles, peering.Review) error { return nil }
			ops.members = func(context.Context, instance.Config, *observe.Profiles) error { return nil }
			ops.boot = func(ctx context.Context, req debian.RAMBootRequest, _ []byte) error {
				if !strings.Contains(prompts.String(), "Erase all data") || req.Target.Identity != fresh.Identity || hosts["beacon"].Identity.UUID != "" {
					t.Fatal("unapproved or repeated disk handoff")
				}
				must(t, req.VerifyReservation(ctx))
				writes = append(writes, "disk")
				hosts["beacon"], voters["beacon"] = fresh, 4
				if fault == "after disk" {
					cancel()
				}
				return debian.ErrHandoffUnconfirmed
			}
			ops.joined = func(_ context.Context, current instance.Config, _ *observe.Profiles) (string, error) {
				if current.Cluster.Trust.Joining != "beacon" || len(current.ControlPlanes()) != 3 || !maps.Equal(voters, map[string]uint64{"beacon": 4, "east": 2, "west": 3}) {
					t.Fatal("wrong final roster")
				}
				live.Nodes["beacon"] = fresh.Identity.UUID
				return "78591409-c5b9-453b-a553-186dc2b343a5", nil
			}
			run := func(ctx context.Context, opts Options) (instance.Config, error) {
				i := installer{desired: c, opts: opts, keys: recoveryKeys{secrets: secret}, ops: ops, verify: func(ctx context.Context) error { return ctx.Err() }}
				i.ui = review.Terminal{Out: &prompts, Line: func(context.Context) (string, error) {
					switch fault {
					case "changed node":
						node.UID = systemUID
					case "changed cluster":
						live.UID = uid
					case "decline removal":
						return "n", nil
					case "decline disk":
						if strings.Contains(prompts.String(), "Erase all data") {
							return "n", nil
						}
					}
					return "yes", nil
				}}
				return i.run(ctx)
			}
			replace := Options{Replace: "beacon"}
			got, err := run(ctx, replace)
			if tc.refusal != "" {
				if err == nil || !strings.Contains(err.Error(), tc.refusal) || strings.Join(writes, ",") != tc.writes {
					t.Fatal("expected a safe stop", err, writes)
				}
				return
			}
			if fault != "lost replies" {
				if !errors.Is(err, context.Canceled) {
					t.Fatal("expected interruption", err, writes)
				}
				// Restart with a fresh installer. Once the stale Node has
				// gone only ordinary enrollment is needed.
				if fault != "after voter" {
					replace = Options{}
				}
				got, err = run(t.Context(), replace)
			}
			must(t, err)
			if got.Cluster.Trust != pins || got.Machines["beacon"].Identity != fresh.Identity || len(live.Nodes) != 3 {
				t.Fatal("identity changed")
			}
			prompts.Reset()
			plan, err := run(t.Context(), Options{PlanOnly: true})
			must(t, err)
			if plan.Cluster.Trust != pins || prompts.Len() != 0 || strings.Join(writes, ",") != "voter,node,disk" {
				t.Fatal("unexpected second pass", writes)
			}
		})
	}
}
