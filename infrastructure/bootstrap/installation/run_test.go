package installation

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/internal/review"
	"github.com/theking90000/chomage/infrastructure/machines/commission"
	"github.com/theking90000/chomage/infrastructure/machines/debian"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/infrastructure/networking"
	"github.com/theking90000/chomage/integrations/gitaccess"
)

const (
	debianID    = "78591401-c5b9-453b-a553-186dc2b343a5"
	installedID = "78591403-c5b9-453b-a553-186dc2b343a5"
	systemUID   = "78591404-c5b9-453b-a553-186dc2b343a5"
)

func installedPlatform(t *testing.T) instance.Config {
	t.Helper()
	c, err := instance.Load("../../../tests/fixtures/offline/chomage.yaml")
	must(t, err)
	c.GitOps = &coreapi.GitOps{Repository: "ssh://git@github.com/synthetic/example.git", Branch: "main"}
	if c.DeliveryPrerequisites() == nil {
		t.Fatal("accepted a platform without the Application controller")
	}
	c.Registries = map[string]coreapi.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	c.Applications = map[string]coreapi.Application{}
	app := coreapi.Application{Package: coreapi.Package{Registry: "packages", Name: "releases/chomage"}, Version: "9.0.0", Digest: "sha256:" + strings.Repeat("b", 64)}
	for _, enabled := range []bool{false, true} {
		c.Cluster.Operator.SelfUpdate = enabled
		c.Applications[coreapi.PlatformName] = app
		must(t, c.DeliveryPrerequisites())
		invalid := app
		invalid.Digest = "latest"
		c.Applications[coreapi.PlatformName] = invalid
		if c.DeliveryPrerequisites() == nil {
			t.Fatal("accepted a mutable platform release")
		}
	}
	c.Cluster.Operator.SelfUpdate = false
	c.Applications[coreapi.PlatformName] = app
	m := machine(t)
	c.Cluster.Trust.SystemUID = ""
	c.Machines = map[string]coreapi.Machine{"beacon": {Role: m.Role, Provisioning: &coreapi.Provisioning{Address: m.Address}}}
	pub := func(b byte) string {
		k, err := networking.PublicKey(bytes.Repeat([]byte{b}, 32))
		must(t, err)
		return k
	}
	c.Tunnel = &networkplan.ResolvedNetwork{Name: "backbone", Hub: "beacon", Endpoint: "192.0.2.10:51820", Subnet: "10.68.0.0/24",
		Operator: &networkplan.WireGuardPeer{PublicKey: pub(1), Address: "10.68.0.254"},
		Members:  networkplan.Topology{"10.68.0.1": {Address: "10.68.0.1", Endpoint: "192.0.2.10:51820", Relay: true}},
		Peers:    map[string]networkplan.WireGuardPeer{"beacon": {Address: "10.68.0.1", PublicKey: pub(3)}}}
	return c
}

func TestInstallationRequiresManagementNetwork(t *testing.T) {
	for _, remove := range []func(*instance.Config){
		func(c *instance.Config) { c.Tunnel = nil },
		func(c *instance.Config) { c.Tunnel.Operator = nil },
		func(c *instance.Config) { c.Tunnel.Members = nil },
		func(c *instance.Config) { c.Tunnel.Members = networkplan.Topology{} },
		func(c *instance.Config) { c.Tunnel.Endpoint = "192.0.2.11:51820" },
	} {
		c := installedPlatform(t)
		remove(&c)
		if supported(c) == nil {
			t.Fatal("accepted a public or incomplete management path")
		}
	}
}

func TestExistingMachineHasNoPromptOrWrite(t *testing.T) {
	c := installedPlatform(t)
	c.Machines["beacon"] = coreapi.Machine{Role: "controlplane"}
	m := machine(t)
	m.Provisioning, m.ObservedLink = nil, "ens3"
	i := installer{desired: c}
	i.ops.machine = func(context.Context, instance.Config, *observe.Profiles, string) (coreapi.Machine, error) {
		return m, nil
	}
	i.ops.membership = func(context.Context, instance.Config, *observe.Profiles) (observe.Membership, error) {
		return observe.Membership{UID: systemUID, Nodes: map[string]string{"beacon": m.Identity.UUID}}, nil
	}
	i.desired.Retired = map[string]string{"former": debianID}
	got, err := i.run(t.Context())
	must(t, err)
	if got.Cluster.Trust.SystemUID != systemUID || c.Cluster.Trust.SystemUID != "" || !c.Machines["beacon"].NeedsDiscovery() {
		t.Fatal("observation changed intent")
	}
	i.ops.machine = func(context.Context, instance.Config, *observe.Profiles, string) (coreapi.Machine, error) {
		return coreapi.Machine{}, observe.ErrTalosUnavailable
	}
	if _, err := i.run(t.Context()); err == nil {
		t.Fatal("treated a registered machine as fresh Debian")
	}
	i.ops.machine = func(context.Context, instance.Config, *observe.Profiles, string) (coreapi.Machine, error) {
		return m, nil
	}
	i.ops.membership = func(context.Context, instance.Config, *observe.Profiles) (observe.Membership, error) {
		return observe.Membership{}, observe.ErrKubernetesUnavailable
	}
	if _, err = i.run(t.Context()); !errors.Is(err, observe.ErrKubernetesUnavailable) {
		t.Fatal("unobserved retirement allowed commissioning", err)
	}
	i.desired.Retired = nil
	i.ops.check = func(context.Context, instance.Config, *observe.Profiles) (proof, error) {
		return proof{}, commission.ErrUnsafe
	}
	if _, err = i.run(t.Context()); !errors.Is(err, commission.ErrUnsafe) {
		t.Fatal("missing Kubernetes API authorized etcd initialization")
	}
}

func TestUnreachableMachineWithoutProvisioningStopsBeforeSSH(t *testing.T) {
	c := installedPlatform(t)
	c.Machines["beacon"] = coreapi.Machine{Role: "controlplane"}
	i := installer{desired: c, verify: func(ctx context.Context) error { return ctx.Err() }}
	i.ops.machine = func(context.Context, instance.Config, *observe.Profiles, string) (coreapi.Machine, error) {
		return coreapi.Machine{}, observe.ErrTalosUnavailable
	}
	i.ops.membership = func(context.Context, instance.Config, *observe.Profiles) (observe.Membership, error) {
		return observe.Membership{}, observe.ErrKubernetesUnavailable
	}
	i.ops.probe = func(context.Context, string, uint16) (string, error) {
		t.Fatal("attempted SSH without a provisioning target")
		return "", nil
	}
	for _, plan := range []bool{true, false} {
		i.opts.PlanOnly = plan
		if _, err := i.run(t.Context()); err == nil || !strings.Contains(err.Error(), "spec.provisioning.address") {
			t.Fatal("missing provisioning target was not reported", err)
		}
	}
}

func TestWipeRequiresExplicitConsent(t *testing.T) {
	m := machine(t)
	for _, answer := range []string{"", "no", "garbage", "y", "yes"} {
		var out bytes.Buffer
		ui := review.Terminal{Out: &out, Line: func(context.Context) (string, error) { return answer, nil }}
		i := installer{ui: ui}
		err := i.wipe(t.Context(), "beacon", m, debian.RAMBootRequest{})
		if (err == nil) != (answer == "yes" || answer == "y") || !strings.Contains(out.String(), m.Identity.Disk) || !strings.Contains(out.String(), m.Address) || !strings.Contains(out.String(), "SHA256:") {
			t.Fatal("incorrect wipe approval", err)
		}
	}
}

func TestExistingEtcdOnlyWaitsForKubernetes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := installer{}
		checks := 0
		i.ops.check = func(context.Context, instance.Config, *observe.Profiles) (proof, error) {
			checks++
			if checks == 1 {
				return proof{}, commission.ErrPending
			}
			return proof{}, commission.ErrEtcdActive
		}
		i.ops.ready = func(context.Context, instance.Config, *observe.Profiles) (string, error) { return systemUID, nil }
		i.ops.membership = func(context.Context, instance.Config, *observe.Profiles) (observe.Membership, error) {
			return observe.Membership{UID: systemUID}, nil
		}
		got, err := i.commission(t.Context(), instance.Installation{}, false)
		if err != nil || got.UID != systemUID || checks != 2 {
			t.Fatal("expected readiness without a bootstrap proof", err)
		}
	})
}

func TestRemoteDispatchRequiresCurrentGitOnce(t *testing.T) {
	n := 0
	i := installer{verify: func(context.Context) error { n++; return gitaccess.ErrRevision }}
	check := i.once()
	if !errors.Is(check(t.Context()), gitaccess.ErrRevision) || !errors.Is(check(t.Context()), gitaccess.ErrRevision) || n != 1 {
		t.Fatal("replayed a stale operation")
	}
}

func TestMemberOrder(t *testing.T) {
	worker := coreapi.Machine{Role: "worker"}
	c := instance.Config{
		Machines: map[string]coreapi.Machine{
			"hub": {Role: "controlplane"}, "west": worker, "east": worker,
			"beta": worker, "arm": worker, "done": worker,
		},
		Tunnel: &networkplan.ResolvedNetwork{
			Peers: map[string]networkplan.WireGuardPeer{"west": {Address: "10.68.0.2"}, "east": {Address: "10.68.0.3"}},
			Members: networkplan.Topology{
				"10.68.0.2": {Relay: true, Endpoint: "192.0.2.20:51820"},
				"10.68.0.3": {Relay: true, Endpoint: "192.0.2.30:51820"},
			},
		},
	}
	registered := map[string]coreapi.Machine{"done": worker, "hub": c.Machines["hub"]}
	if got := memberOrder(c, registered, ""); !slices.Equal(got, []string{"east", "west", "arm", "beta"}) {
		t.Fatal(got)
	}
	if got := memberOrder(c, registered, "beta"); !slices.Equal(got, []string{"beta", "east", "west", "arm"}) {
		t.Fatal(got)
	}
	if got := memberOrder(c, c.Machines, "beta"); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestJoinStartsAfterExistingNetworksAndResumesFromRegistration(t *testing.T) {
	c := installedPlatform(t)
	c.Retired = map[string]string{"former": debianID}
	c.Machines["west"] = coreapi.Machine{Role: "worker"}
	workerKey, err := networking.PublicKey(bytes.Repeat([]byte{4}, 32))
	must(t, err)
	external, err := networking.PublicKey(bytes.Repeat([]byte{2}, 32))
	must(t, err)
	c.Tunnel.Peers["west"] = networkplan.WireGuardPeer{Address: "10.68.0.2", PublicKey: workerKey}
	c.Tunnel.External = map[string]string{"10.68.0.42": external}
	for _, ip := range []string{"10.68.0.2", "10.68.0.42"} {
		c.Tunnel.Members[ip] = networkingapi.NetworkMember{Address: ip}
	}
	hub := machine(t)
	worker := hub
	worker.Hostname, worker.Role, worker.Address = "west", "worker", "192.168.10.11"
	worker.Identity.UUID, worker.Identity.MAC = installedID, "02:00:00:00:00:11"
	worker.Provisioning, worker.ObservedLink = nil, "eth0"
	nodes := map[string]string{"beacon": hub.Identity.UUID}
	var events []string
	i := installer{desired: c, verify: func(ctx context.Context) error { return ctx.Err() }}
	i.ops.machine = func(_ context.Context, _ instance.Config, _ *observe.Profiles, name string) (coreapi.Machine, error) {
		events = append(events, name)
		if name == "beacon" {
			return hub, nil
		}
		return worker, nil
	}
	i.ops.membership = func(context.Context, instance.Config, *observe.Profiles) (observe.Membership, error) {
		return observe.Membership{UID: systemUID, Nodes: nodes}, nil
	}
	interrupted := true
	i.ops.beforeJoin = func(_ context.Context, _ *installer, prior instance.Config) (string, error) {
		events = append(events, "network")
		if prior.Validate() != nil || prior.NodeAddress("west") != "" || len(prior.Tunnel.External) != 1 {
			t.Fatal("invalid current network")
		}
		if interrupted {
			return "", context.Canceled
		}
		return "west", nil
	}
	i.ops.joined = func(_ context.Context, view instance.Config, _ *observe.Profiles) (string, error) {
		events = append(events, "joined")
		if view.ValidateCredentials() != nil || view.Cluster.Trust.Joining != "west" || view.NodeAddress("west") == "" {
			t.Fatal("invalid join view")
		}
		nodes["west"] = worker.Identity.UUID
		return systemUID, nil
	}
	if _, err := i.run(t.Context()); !errors.Is(err, context.Canceled) || strings.Join(events, ",") != "beacon,network" {
		t.Fatal("worker reached before verified network", err, events)
	}
	interrupted, events = false, nil
	i.opts.PlanOnly = true
	var need Need
	if _, err := i.run(t.Context()); !errors.As(err, &need) || strings.Join(events, ",") != "beacon,network,west" {
		t.Fatal("plan advanced join", err, events)
	}
	i.opts.PlanOnly = false
	events = nil
	_, err = i.run(t.Context())
	must(t, err)
	if strings.Join(events, ",") != "beacon,network,west,joined" {
		t.Fatal(events)
	}
	events = nil
	_, err = i.run(t.Context())
	must(t, err)
	if strings.Join(events, ",") != "beacon,west" || c.Cluster.Trust.SystemUID != "" || !c.Machines["west"].NeedsDiscovery() {
		t.Fatal("replayed join or changed intent", events)
	}
}

func TestResumeControlPlaneBeforeNodeRegistration(t *testing.T) {
	c := installedPlatform(t)
	hub := machine(t)
	next := hub
	next.Hostname, next.Address = "east", "192.0.2.11"
	next.Provisioning, next.ObservedLink = nil, "ens3"
	next.Identity.UUID, next.Identity.MAC = installedID, "02:00:00:00:00:11"
	c.Machines["east"] = coreapi.Machine{Role: "controlplane"}
	public, err := networking.PublicKey(bytes.Repeat([]byte{7}, 32))
	must(t, err)
	c.Tunnel.ControlPlanes = map[string]bool{"beacon": true, "east": true}
	c.Tunnel.Peers["east"] = networkplan.WireGuardPeer{PublicKey: public, Address: "10.68.0.2"}
	// This joining control plane initiates WireGuard to the registered gateway.
	c.Tunnel.Members["10.68.0.2"] = networkingapi.NetworkMember{Machine: "east", Address: "10.68.0.2"}
	i := installer{desired: c, verify: func(ctx context.Context) error { return ctx.Err() }}
	i.ops.machine = func(_ context.Context, _ instance.Config, _ *observe.Profiles, name string) (coreapi.Machine, error) {
		if name == "east" {
			return next, nil
		}
		return hub, nil
	}
	nodes := map[string]string{"beacon": hub.Identity.UUID}
	i.ops.membership = func(context.Context, instance.Config, *observe.Profiles) (observe.Membership, error) {
		return observe.Membership{UID: systemUID, Nodes: nodes}, nil
	}
	checks := 0
	i.ops.joined = func(_ context.Context, view instance.Config, _ *observe.Profiles) (string, error) {
		before, after, err := view.JoinNetworks()
		if err != nil || len(before.ControlPlanes()) != 1 || len(after.ControlPlanes()) != 2 || after.Cluster.Trust.SystemUID != systemUID {
			t.Fatal("join changed the cluster identity or selected the wrong members", err)
		}
		checks++
		nodes["east"] = installedID
		return installedID, nil
	}
	for range 2 {
		_, err := i.run(t.Context())
		must(t, err)
	}
	if checks != 1 {
		t.Fatal("join repeated", checks)
	}
	i.ops.membership = func(context.Context, instance.Config, *observe.Profiles) (observe.Membership, error) {
		return observe.Membership{}, observe.ErrKubernetesUnavailable
	}
	if _, err := i.run(t.Context()); err == nil {
		t.Fatal("missing cluster evidence allowed commissioning")
	}
}
