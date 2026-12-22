package observe

import (
	"errors"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

func TestRediscoverWithoutGitInventory(t *testing.T) {
	expected, _ := memberViews(t, memberIntent(t, instance.Prepared))
	f := memberTranscript(t, expected)
	desired := expected
	desired.Cluster.Trust.SystemUID = ""
	desired.Machines = map[string]coreapi.Machine{}
	for name, m := range expected.Machines {
		desired.Machines[name] = coreapi.Machine{Role: m.Role, Hostname: m.Hostname}
	}
	mustMember(t, desired.ValidateAccess())
	live, err := membership(t.Context(), f, desired)
	mustMember(t, err)
	if live.UID != expected.Cluster.Trust.SystemUID || len(live.Nodes) != len(expected.Machines) {
		t.Fatal("missing cluster identity")
	}
	for name, want := range expected.Machines {
		found, err := inspectMachine(t.Context(), f, desired, name)
		mustMember(t, err)
		if found.Address != want.Address || found.Identity != want.Identity || found.Identity.UUID != live.Nodes[name] || found.Uplink() != want.Uplink() || found.Arch != want.Arch || found.Firmware != want.Firmware || found.Provisioning != nil {
			t.Fatalf("incorrect live facts for %s", name)
		}
	}
	if !desired.Machines["beacon"].NeedsDiscovery() || desired.Cluster.Trust.SystemUID != "" {
		t.Fatal("discovery mutated intent")
	}
}

func TestTalosUplinkIndependentOfSSH(t *testing.T) {
	c, _ := memberViews(t, memberIntent(t, instance.Prepared))
	f := memberTranscript(t, c)
	want := c.Machines["beacon"]
	for _, p := range []*coreapi.Provisioning{nil, {Address: "192.0.2.99"}} {
		c.Machines["beacon"] = coreapi.Machine{Role: want.Role, Hostname: want.Hostname, Provisioning: p}
		got, err := inspectMachine(t.Context(), f, c, "beacon")
		mustMember(t, err)
		if got.Address != want.Address || got.Provisioning != nil || got.Uplink() != want.Uplink() {
			t.Fatal("SSH settings affected the observed Talos uplink")
		}
	}
	data := f.talosData[hubNodeIP]
	replaceMember(t, data, observedLinks, "uplink0", "")
	got, err := inspectMachine(t.Context(), f, c, "beacon")
	mustMember(t, err)
	if got.Identity != want.Identity || got.Address != want.Address || got.Uplink() != want.Uplink() {
		t.Fatal("failed to discover an unpinned uplink from the default route")
	}
	data[observedRoutes] = ""
	if _, err := inspectMachine(t.Context(), f, c, "beacon"); err == nil || errors.Is(err, ErrTalosUnavailable) {
		t.Fatal("missing route evidence must stop authenticated discovery")
	}
	c.Machines["beacon"] = want
	_, err = inspectMachine(t.Context(), f, c, "beacon")
	mustMember(t, err)
}

func TestDefaultRouteCannotOverrideUplinkIdentity(t *testing.T) {
	c, _ := memberViews(t, memberIntent(t, instance.Prepared))
	want := c.Machines["beacon"]
	for _, test := range []string{"pinned MAC", "conflicting alias", "missing alias MAC", "ambiguous address", "wrong address index"} {
		t.Run(test, func(t *testing.T) {
			f := memberTranscript(t, c)
			data := f.talosData[hubNodeIP]
			m := coreapi.Machine{Role: want.Role, Hostname: want.Hostname}
			switch test {
			case "pinned MAC":
				m.Identity = want.Identity
				m.Identity.MAC = "02:00:00:00:00:fe"
			case "conflicting alias":
				replaceMember(t, data, observedLinks, "uplink0", "")
				replaceMember(t, data, observedLinks, `"kind":"wireguard"`, `"kind":"wireguard","alias":"uplink0"`)
			case "missing alias MAC":
				replaceMember(t, data, observedLinks, want.Identity.MAC, "")
			case "ambiguous address":
				replaceMember(t, data, observedLinks, "uplink0", "")
				data[observedAddresses] += `{"node":"` + hubNodeIP + `","metadata":{"id":"ens3/192.0.2.33/24"},"spec":{"address":"192.0.2.33/24","linkName":"ens3"}}`
			case "wrong address index":
				replaceMember(t, data, observedAddresses, `"linkName":"ens3"`, `"linkName":"ens3","linkIndex":9`)
			}
			c.Machines["beacon"] = m
			defer func() { c.Machines["beacon"] = want }()
			if _, err := inspectMachine(t.Context(), f, c, "beacon"); err == nil || errors.Is(err, ErrTalosUnavailable) {
				t.Fatal("accepted inconsistent uplink or allowed SSH fallback", err)
			}
		})
	}
}

func TestInvalidNamespaceIsNotAnAbsentAPI(t *testing.T) {
	c, _ := memberViews(t, memberIntent(t, instance.Prepared))
	f := memberTranscript(t, c)
	f.kubeData["/api/v1/namespaces/kube-system"] = "{}"
	if _, err := membership(t.Context(), f, c); !errors.Is(err, errMembers) {
		t.Fatal("invalid cluster identity accepted for installation", err)
	}
}

func TestPartialTalosEvidenceNeverSuggestsDebian(t *testing.T) {
	c, _ := memberViews(t, memberIntent(t, instance.Prepared))
	for _, step := range []string{bootQuery, "get hostname --output json", "get systemdisk --output json", observedAddresses} {
		f := memberTranscript(t, c)
		f.talosData[hubNodeIP][step] = ""
		if _, err := inspectMachine(t.Context(), f, c, "beacon"); err == nil || errors.Is(err, ErrTalosUnavailable) != (step == bootQuery) {
			t.Fatalf("unsafe fallback for %s, %v", step, err)
		}
	}
}

func TestRetirementRequiresCompleteMembership(t *testing.T) {
	for _, test := range []string{"absent", "renamed", "conflicting-name", "unavailable", "truncated"} {
		t.Run(test, func(t *testing.T) {
			c, _ := memberViews(t, memberIntent(t, instance.Prepared))
			f := memberTranscript(t, c)
			const former = "78591404-c5b9-453b-a553-186dc2b343a5"
			c.Retired = map[string]string{"former": former}
			switch test {
			case "renamed":
				f.kubeData[nodesPath] = strings.Replace(f.kubeData[nodesPath], c.Machines["east"].Identity.UUID, former, 1)
			case "conflicting-name":
				f.kubeData[nodesPath] = strings.Replace(f.kubeData[nodesPath], c.Machines["east"].Hostname, "former", 1)
			case "unavailable":
				f.kubeData[nodesPath] = ""
			case "truncated":
				f.kubeData[nodesPath] = strings.Replace(f.kubeData[nodesPath], `"items":`, `"metadata":{"continue":"next"},"items":`, 1)
			}
			got, err := membership(t.Context(), f, c)
			if (test == "absent") != (err == nil) || err != nil && got.UID != "" {
				t.Fatal("unsafe retirement observation", err)
			}
			if test == "renamed" && !strings.Contains(err.Error(), "retired identity") || test == "conflicting-name" && !strings.Contains(err.Error(), "different identity") {
				t.Fatal("missing retirement diagnostic", err)
			}
		})
	}
}
