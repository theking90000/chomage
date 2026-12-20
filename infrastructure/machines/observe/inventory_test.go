package observe

import (
	"errors"
	"strings"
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
		desired.Machines[name] = intent.Machine{Role: m.Role, Hostname: m.Hostname}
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
	c, _ := memberViews(t, memberIntent(t, intent.Prepared))
	f := memberTranscript(t, c)
	want := c.Machines["beacon"]
	for _, p := range []*intent.Provisioning{nil, {Address: "192.0.2.99"}} {
		c.Machines["beacon"] = intent.Machine{Role: want.Role, Hostname: want.Hostname, Provisioning: p}
		got, err := inspectMachine(t.Context(), f, c, "beacon")
		mustMember(t, err)
		if got.Address != want.Address || got.Provisioning != nil || got.Uplink() != want.Uplink() {
			t.Fatal("SSH settings affected the observed Talos uplink")
		}
	}
	replaceMember(t, f.talosData[hubNodeIP], observedLinks, "uplink0", "other")
	if _, err := inspectMachine(t.Context(), f, c, "beacon"); err == nil {
		t.Fatal("accepted an unidentifiable uplink")
	}
	c.Machines["beacon"] = want
	_, err := inspectMachine(t.Context(), f, c, "beacon")
	mustMember(t, err)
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
		f.talosData[hubNodeIP][step] = ""
		if _, err := inspectMachine(t.Context(), f, c, "beacon"); err == nil || errors.Is(err, ErrTalosUnavailable) != (step == bootQuery) {
			t.Fatalf("unsafe fallback for %s, %v", step, err)
		}
	}
}

func TestRetirementRequiresCompleteMembership(t *testing.T) {
	for _, test := range []string{"absent", "renamed", "conflicting-name", "unavailable", "truncated"} {
		t.Run(test, func(t *testing.T) {
			c, _ := memberViews(t, memberIntent(t, intent.Prepared))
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
