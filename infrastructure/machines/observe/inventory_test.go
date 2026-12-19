package observe

import (
	"errors"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
)

func TestRediscoverWithoutGitInventory(t *testing.T) {
	expected, _ := memberViews(t, memberIntent(t, intent.Prepared))
	f := memberTranscript(t, expected)
	desired := expected
	desired.Cluster.Trust.SystemUID = ""
	desired.Machines = map[string]intent.Machine{}
	for name, m := range expected.Machines {
		desired.Machines[name] = intent.Machine{Address: m.Address, Role: m.Role, Hostname: m.Hostname}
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
		if found.Identity != want.Identity || found.Identity.UUID != live.Nodes[name] || found.Uplink() != want.Uplink() || found.Arch != want.Arch || found.Firmware != want.Firmware || found.Provisioning != nil {
			t.Fatalf("incorrect live facts for %s", name)
		}
	}
	if !desired.Machines["beacon"].NeedsDiscovery() || desired.Cluster.Trust.SystemUID != "" {
		t.Fatal("discovery mutated intent")
	}
}

func TestInvalidNamespaceIsNotAnAbsentAPI(t *testing.T) {
	c, _ := memberViews(t, memberIntent(t, intent.Prepared))
	f := memberTranscript(t, c)
	f.kubeData["/api/v1/namespaces/kube-system"] = "{}"
	if _, err := membership(t.Context(), f, c); !errors.Is(err, errMembers) {
		t.Fatal("invalid cluster identity accepted for installation", err)
	}
}

func TestPartialTalosEvidenceNeverSuggestsDebian(t *testing.T) {
	c, _ := memberViews(t, memberIntent(t, intent.Prepared))
	for _, step := range []string{bootQuery, "get hostname --output json", "get systemdisk --output json", observedAddresses} {
		f := memberTranscript(t, c)
		f.talosData[hubIP][step] = ""
		if _, err := inspectMachine(t.Context(), f, c, "beacon"); err == nil || errors.Is(err, ErrTalosUnavailable) != (step == bootQuery) {
			t.Fatalf("unsafe fallback for %s, %v", step, err)
		}
	}
}
