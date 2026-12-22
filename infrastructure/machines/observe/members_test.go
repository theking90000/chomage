package observe

import (
	"errors"
	"strings"
	"testing"

	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

func TestExistingMembersAndApprovedExtensions(t *testing.T) {
	for _, phase := range []string{instance.Prepared, instance.Installing} {
		c := memberIntent(t, phase)
		prior, desired := memberViews(t, c)
		for _, extended := range []map[string]bool{nil, {"beacon": true}, {"east": true}, {"beacon": true, "east": true}, {"east": false}} {
			f := memberTranscript(t, prior)
			for name, yes := range extended {
				if yes {
					f.setPeers(desired, name)
				}
			}
			check := extensionCheck(t, c, extended)
			if boot, err := check.observe(t.Context(), f); err != nil || boot != "" {
				t.Fatal(phase, extended, "valid transition refused", err, f.calls)
			}
			if extended == nil {
				if _, err := buildCheck(t, prior, nil).observe(t.Context(), f); err != nil {
					t.Fatal("bound preflight", err)
				}
			}
		}
	}
}

func TestJoinedEvidence(t *testing.T) {
	c := memberIntent(t, instance.Installing)
	_, desired := memberViews(t, c)
	f := memberTranscript(t, desired)
	boot, err := buildCheck(t, c, nil).observe(t.Context(), f)
	if err != nil || boot != westBoot {
		t.Fatal("installed worker was not verified", err, f.calls)
	}
	calls := strings.Join(f.calls, "\n")
	if strings.Count(calls, westIP+" "+bootQuery) != 2 || strings.Index(calls, nodesPath) > strings.Index(calls, eastIP+" ") || strings.Index(calls, eastIP+" ") > strings.Index(calls, westIP+" ") {
		t.Fatal("worker read order", calls)
	}
}

func TestPreviousPeerStatusRequiresHealthyMembers(t *testing.T) {
	c := memberIntent(t, instance.Prepared)
	prior, desired := memberViews(t, c)
	for _, name := range []string{"beacon", "east"} {
		f := memberTranscript(t, prior)
		check := buildCheck(t, c, map[string]bool{name: true})
		if boot, err := check.observe(t.Context(), f); boot != "" || !errors.Is(err, ErrJoinPending) {
			t.Fatal("exact former peers were not pending", name, err)
		}
		f.setPeers(desired, name)
		if _, err := check.observe(t.Context(), f); err != nil {
			t.Fatal("retry did not observe convergence", name, err)
		}
		if _, err := buildCheck(t, c, nil).observe(t.Context(), f); err == nil || errors.Is(err, ErrJoinPending) {
			t.Fatal("unapproved topology change treated as pending", name, err)
		}
	}
}

func TestFirstWorkerKeepsRecoveryPeerUntilExplicitlyExtended(t *testing.T) {
	c := memberIntent(t, instance.Installing)
	delete(c.Machines, "east")
	delete(c.Tunnel.Peers, "east")
	prior, desired := memberViews(t, c)
	f := memberTranscript(t, prior)
	first := extensionCheck(t, c, nil)
	if _, err := first.observe(t.Context(), f); err != nil {
		t.Fatal("previous hub with only the recovery peer", err)
	}
	extended := buildCheck(t, c, map[string]bool{"beacon": true})
	if _, err := extended.observe(t.Context(), f); !errors.Is(err, ErrJoinPending) {
		t.Fatal("hub with only the recovery peer must wait for first peer", err)
	}
	f.setPeers(desired, "beacon")
	if _, err := extended.observe(t.Context(), f); err != nil {
		t.Fatal("first peer extension", err)
	}
	requireMemberFailure(t, first, f)
	// A new worker must not be registered before installation.
	f.kubeData[nodesPath] = memberTranscript(t, desired).kubeData[nodesPath]
	requireMemberFailure(t, extended, f)
}

func TestMembershipTargetGuards(t *testing.T) {
	c := memberIntent(t, instance.Prepared)
	prior, _ := memberViews(t, c)
	var a Access
	for _, selection := range []map[string]bool{{"west": true}, {"ahead": true}, {"unknown": false}, {"": true}} {
		if err := a.CheckMembers(t.Context(), c, selection); err == nil || errors.Is(err, ErrProfile) {
			t.Fatal("invalid extension reached credentials", selection)
		}
	}
	if err := a.CheckMembers(t.Context(), prior, map[string]bool{"beacon": true}); err == nil || errors.Is(err, ErrProfile) {
		t.Fatal("bound cluster approved a new peer")
	}
	for _, phase := range []string{"", instance.Prepared, "booting", instance.StartingEtcd} {
		x := c
		x.Cluster.Trust.Pending = phase
		if boot, err := a.Joined(t.Context(), x); boot != "" || !errors.Is(err, errMembers) {
			t.Fatal("invalid worker phase", phase, err)
		}
	}
	for _, alter := range []func(*instance.Config){
		func(c *instance.Config) { c.Cluster.Trust.Pending = "booting" },
		func(c *instance.Config) { c.Cluster.Trust.Joining = "beacon" },
		func(c *instance.Config) { c.Cluster.Trust.SystemUID = "" },
		func(c *instance.Config) { c.Tunnel = nil },
		func(c *instance.Config) { c.Cluster.Trust.Pending, c.Cluster.Trust.Joining = "", "" },
	} {
		x := c
		alter(&x)
		if err := a.CheckMembers(t.Context(), x, nil); err == nil || errors.Is(err, ErrProfile) {
			t.Fatal("invalid target reached credentials", err)
		}
	}
}

func replaceMember(t *testing.T, data map[string]string, key, old, updated string) {
	t.Helper()
	before := data[key]
	data[key] = strings.Replace(before, old, updated, 1)
	if before == data[key] {
		t.Fatal("ineffective fixture", key, old)
	}
}

func requireMemberFailure(t *testing.T, check memberCheck, f *memberFake) {
	t.Helper()
	boot, err := check.observe(t.Context(), f)
	if boot != "" || err == nil || errors.Is(err, ErrJoinPending) || strings.Contains(err.Error(), "UNPRINTABLE") {
		t.Fatal("hard failure did not stop safely", err)
	}
}

func TestClusterIdentityGatesEverySpoke(t *testing.T) {
	c := memberIntent(t, instance.Prepared)
	prior, desired := memberViews(t, c)
	// Even a proven previous peer set cannot hide a platform conflict.
	check := buildCheck(t, c, map[string]bool{"beacon": true})
	for _, tc := range []struct{ name, key, before, after string }{
		{"wrong RPC source", bootQuery, hubNodeIP, eastIP},
		{"platform", "version --json", "metal", "cloud"},
		{"Talos release", "get version --output json", "v1.14.8", "v1.14.7"},
		{"role", "get machinetype --output json", "controlplane", "worker"},
		{"disk", "get disks --output json", "42949672960", "42949672448"},
		{"health", "get machinestatus --output json", `"ready":true`, `"ready":false`},
		{"unhealthy voter", "get services --output json", `"healthy":true`, `"healthy":false`},
		{"local voter", voterQuery, "123abc123abc123a", "123abc123abc123b"},
		{"learner", "etcd members", "false", "true"},
		{"extra voter", "etcd members", "false\n", "false\n192.0.2.10 123abc123abc123b extra https://10.68.0.4:2380 https://10.68.0.4:2379 false\n"},
		{"wrong listener", observedListeners, "127.0.0.1", "0.0.0.0"},
		{"unexpected peer", observedLinks, prior.Tunnel.Peers["east"].PublicKey, desired.Tunnel.Peers["west"].PublicKey},
		{"wrong allowed address", observedLinks, eastIP + "/32", eastIP + "/24"},
		{"cluster UID", systemPath, prior.Cluster.Trust.SystemUID, westBoot},
		{"deleting namespace", systemPath, "Active", "Terminating"},
		{"version", "/version", "v1.37.1", "v1.37.0"},
		{"API health", "/readyz", "ok", "UNPRINTABLE"},
		{"extra node", nodesPath, `"items":[`, `"items":[{"metadata":{"name":"extra"}},`},
		{"duplicate list key", nodesPath, `"items":[`, `"Items":[{"metadata":{"name":"extra"}}],"items":[`},
		{"duplicate peer key", observedLinks, `"peers":[`, `"peers":[{}],"peers":[`},
		{"duplicate RPC identity", bootQuery, `"node":`, `"node":"other","node":`},
		{"pagination", nodesPath, `"items":`, `"metadata":{"remainingItemCount":1},"items":`},
		{"node role", nodesPath, "node-role.kubernetes.io/control-plane", "worker"},
		{"node health", nodesPath, `"Ready","status":"True"`, `"Ready","status":"False"`},
		{"duplicate condition", nodesPath, `"conditions":[`, `"conditions":[{"type":"Ready","status":"True"},`},
		{"wrong kubelet", nodesPath, "v1.37.1", "v1.37.2"},
		{"wrong internal IP", nodesPath, eastIP, westIP},
		{"extra internal IP", nodesPath, `"addresses":[`, `"addresses":[{"type":"InternalIP","address":"10.68.0.1"},`},
		{"hub changed boot", nodesPath, "7127637a", "7127637b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := memberTranscript(t, prior)
			data := f.talosData[hubNodeIP]
			if strings.HasPrefix(tc.key, "/") {
				data = f.kubeData
			}
			replaceMember(t, data, tc.key, tc.before, tc.after)
			requireMemberFailure(t, check, f)
			for _, call := range f.calls {
				if strings.HasPrefix(call, eastIP+" ") {
					t.Fatal("used the proxy before authenticating the cluster", call)
				}
			}
		})
	}
}

func TestJoinedRejectsContradictoryEvidence(t *testing.T) {
	c := memberIntent(t, instance.Installing)
	_, desired := memberViews(t, c)
	check := buildCheck(t, c, nil)
	for _, tc := range []struct{ name, ip, key, before, after string }{
		{"older member drift", eastIP, observedLinks, westIP + "/32", westIP + "/24"},
		{"older member boot", eastIP, bootQuery, "7127637a", "7127637b"},
		{"older member health", eastIP, "get machinestatus --output json", "true", "false"},
		{"worker hardware", westIP, "get systeminformation --output json", desired.Machines["west"].Identity.UUID, desired.Machines["east"].Identity.UUID},
		{"worker key", westIP, observedLinks, desired.Tunnel.Peers["west"].PublicKey, desired.Tunnel.Peers["east"].PublicKey},
		{"worker endpoint", westIP, observedLinks, desired.Tunnel.Endpoint, "203.0.113.31:51821"},
		{"worker IPs", westIP, observedLinks, eastIP + "/32", eastIP + "/24"},
		{"worker firmware", westIP, "ls /sys/firmware", "efi", "acpi\ndmi"},
		{"worker architecture", westIP, "version --json", "arm64", "amd64"},
		{"worker role", westIP, "get machinetype --output json", "worker", "controlplane"},
		{"worker phase", westIP, "get machinestatus --output json", "running", "maintenance"},
		{"worker disk", westIP, "get disks --output json", "/dev/vda", "/dev/vdb"},
		{"installer", westIP, imageQuery, "sha256:", "sha256:00"},
		{"failed installer", westIP, imageQuery, `"phase":"installed"`, `"phase":"installed","error":"UNPRINTABLE"`},
		{"installation metadata", westIP, imageQuery, "runtime", "UNPRINTABLE"},
		{"Kubernetes boot", "", nodesPath, westBoot, "7127637a-7789-4bb3-b366-000000000004"},
		{"Kubernetes hardware", "", nodesPath, desired.Machines["west"].Identity.UUID, desired.Machines["east"].Identity.UUID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := memberTranscript(t, desired)
			data := f.talosData[tc.ip]
			if tc.ip == "" {
				data = f.kubeData
			}
			replaceMember(t, data, tc.key, tc.before, tc.after)
			requireMemberFailure(t, check, f)
			if tc.ip == eastIP && strings.Contains(strings.Join(f.calls, "\n"), westIP+" ") {
				t.Fatal("new worker probed after existing worker mismatch")
			}
		})
	}
	for _, tc := range []struct{ ip, key, before, after string }{
		{westIP, bootQuery, westBoot, "7127637a-7789-4bb3-b366-000000000004"},
		{"", nodesPath, "9127637a", "9127637b"},
		{"", systemPath, desired.Cluster.Trust.SystemUID, westBoot},
	} {
		f := memberTranscript(t, desired)
		count := 0
		f.alter = func(ip, key, v string) string {
			if ip == tc.ip && key == tc.key {
				count++
				if count == 2 {
					return strings.Replace(v, tc.before, tc.after, 1)
				}
			}
			return v
		}
		requireMemberFailure(t, check, f)
	}
}

func TestJoinedWaitsOnlyForTheNewWorker(t *testing.T) {
	c := memberIntent(t, instance.Installing)
	prior, desired := memberViews(t, c)
	check := buildCheck(t, c, nil)
	for _, update := range []func(*memberFake){
		func(f *memberFake) { f.talosData[westIP][bootQuery] = "" },
		func(f *memberFake) { f.talosData[westIP][observedLinks] = "" },
		func(f *memberFake) {
			replaceMember(t, f.talosData[westIP], imageQuery, "installed", "waiting-for-reboot")
		},
		func(f *memberFake) {
			replaceMember(t, f.talosData[westIP], "get machinestatus --output json", "true", "false")
		},
		func(f *memberFake) { f.kubeData[nodesPath] = memberTranscript(t, prior).kubeData[nodesPath] },
		func(f *memberFake) {
			data := f.kubeData[nodesPath]
			at := strings.LastIndex(data, `"Ready","status":"True"`)
			f.kubeData[nodesPath] = data[:at] + strings.Replace(data[at:], "True", "False", 1)
		},
	} {
		f := memberTranscript(t, desired)
		update(f)
		if boot, err := check.observe(t.Context(), f); boot != "" || !errors.Is(err, ErrJoinPending) {
			t.Fatal("worker startup should allow a fresh observation", err)
		}
	}
}

func TestJoiningControlPlaneWaitsForRoleLabel(t *testing.T) {
	_, c := memberViews(t, memberIntent(t, instance.Installing))
	f := memberTranscript(t, c)
	west := c.Machines["west"]
	west.Role = "controlplane"
	c.Machines["west"] = west
	c.Tunnel.ControlPlanes = map[string]bool{"beacon": true, "west": true}
	check := extensionCheck(t, c, nil)
	check.joining = "west"
	read := func(want error) {
		t.Helper()
		_, err := check.nodes(t.Context(), f, nil, nil)
		if !errors.Is(err, want) {
			t.Fatalf("got %v, want %v", err, want)
		}
	}
	read(ErrJoinPending)
	check.joining = ""
	read(errMembers)
	check.joining = "west"
	replaceMember(t, f.kubeData, nodesPath, westIP, eastIP)
	read(errMembers)
	f = memberTranscript(t, c)
	replaceMember(t, f.kubeData, nodesPath, `"kubernetes.io/hostname":"talos-west"`, `"kubernetes.io/hostname":"talos-west","node-role.kubernetes.io/control-plane":""`)
	read(nil)
	west.Role = "worker"
	c.Machines["west"] = west
	check = extensionCheck(t, c, nil)
	check.joining = "west"
	read(errMembers)
}

func TestControlPlaneAdmissionRequiresExactVoters(t *testing.T) {
	_, f := newFake(t)
	expected := map[string]string{"alpha": hubNodeIP, "east": eastIP, "west": westIP}
	const current = "NODE ID HOSTNAME PEER URLS CLIENT URLS LEARNER\n" +
		hubIP + " 1 alpha https://10.68.0.1:2380 https://10.68.0.1:2379 false\n" +
		hubIP + " 2 east https://10.68.0.2:2380 https://10.68.0.2:2379 false\n"
	const last = hubIP + " 3 west https://10.68.0.3:2380 https://10.68.0.3:2379 false\n"
	for _, tc := range []struct {
		row  string
		want error
	}{
		{last, nil},
		{"", ErrJoinPending},
		{strings.Replace(last, "false", "true", 1), ErrJoinPending},
		{strings.Replace(last, " 3 ", " 2 ", 1), errMembers},
		{strings.Replace(last, "west", "other", 1), errMembers},
		{strings.Replace(last, westIP, eastIP, 1), errMembers},
	} {
		f.ts["etcd members"] = current + tc.row
		ids, err := voterIDs(t.Context(), f, hubIP, expected, "west")
		if !errors.Is(err, tc.want) || err == nil && (len(ids) != 3 || ids["west"] != 3) {
			t.Fatal("wrong voting membership decision", tc.row, ids, err)
		}
	}
}
