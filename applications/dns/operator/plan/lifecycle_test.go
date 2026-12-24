package plan

import (
	"slices"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/theking90000/chomage/applications/dns/api"
	"github.com/theking90000/chomage/applications/dns/operator/evidence"
)

func TestVerifiedWithdrawalAcrossInterruptions(t *testing.T) {
	z := zone("example", "example.org")
	profile := evidence.Zone{Provider: "example", InstallationID: installation, Domain: z.Spec.Domain, AccountID: strings.Repeat("a", 32), ZoneID: strings.Repeat("1", 32)}
	zones := []api.DNSZone{z}
	records := []api.DNSRecord{record("first", "www.example.org", "192.0.2.1"), record("second", "www.example.org", "192.0.2.2")}
	key := Key{string(z.UID), records[0].Spec.Domain, "A"}
	inventory := Snapshot{ValidUntil: now.Add(time.Minute), Bindings: map[string]Binding{string(z.UID): {now.Add(time.Minute), z.Generation, profile}},
		Sources: map[Key]Source{}, Owned: map[Key]Observation{key: {Targets: []string{}}}}
	expect := func(action string) Difference {
		t.Helper()
		d := Compare(installation, zones, records, inventory, now)
		if d.Action != action {
			t.Fatalf("want %s, got %+v", action, d)
		}
		return d
	}
	for i, r := range records {
		d := expect("Protect")
		if d.UID != string(r.UID) || d.Version != r.ResourceVersion {
			t.Fatal("unconditional protection")
		}
		records[i].Finalizers = []string{"dns.chomage.dev/publication"}
	}
	inventory.MissingSources = true
	expect("Blocked")
	inventory.MissingSources = false
	add := expect("Create")
	s := Source{Namespace: profile.Namespace(), Name: profile.ChildName(key.Domain, key.Type), UID: "child", Version: "6", Active: add.Active}
	inventory.Sources[key] = s
	expect("Blocked")
	inventory.Owned[key] = Observation{s.UID, s.Version, []string{"192.0.2.1", "192.0.2.2"}}
	expect("Converged")
	p := Build(installation, zones, records)
	if !Verified(records[0], p, inventory, now) || Verified(records[0], p, inventory, inventory.ValidUntil) {
		t.Fatal("wrong verification lifetime")
	}
	inventory.Owned[key] = Observation{s.UID, s.Version, []string{"192.0.2.1"}}
	if Verified(records[0], p, inventory, now) {
		t.Fatal("verified a partial union")
	}
	expect("Blocked")
	inventory.Owned[key] = Observation{s.UID, s.Version, Targets(s.Active)}
	original := records[0].UID
	records[0].UID = "replacement"
	expect("Blocked")
	records[0].UID = original
	zones[0].UID = "new-zone"
	expect("Blocked")
	zones[0].UID = z.UID
	deletion := metav1.NewTime(now)
	records[0].Spec.Domain = "unmatched.example.net"
	records[0].Generation++
	expect("Blocked")
	records[0].DeletionTimestamp = &deletion
	d := expect("Replace")
	if !slices.Equal(Targets(d.Active), []string{"192.0.2.2"}) || len(d.Retiring) != 1 || d.Retiring[0].UID != string(original) || d.UID != s.UID || d.Version != s.Version {
		t.Fatal("lost survivor, retiring UID or write preconditions", d)
	}
	s.Version, s.Active, s.Retiring = "7", d.Active, d.Retiring
	inventory.Sources[key] = s
	expect("Blocked")
	inventory.Owned[key] = Observation{s.UID, s.Version, Targets(s.Active)}
	ack := expect("Acknowledge")
	s.Version, s.Retiring = "8", ack.Retiring
	inventory.Sources[key] = s
	expect("Blocked") // identical answers do not refresh proof for a new revision
	inventory.Owned[key] = Observation{s.UID, s.Version, Targets(s.Active)}
	inventory.MissingSources = true
	expect("Blocked")
	inventory.MissingSources = false
	if release := expect("Release"); release.UID != string(original) {
		t.Fatal("wrong finalizer", release)
	}
	records = records[1:]
	expect("Converged")

	zones[0].DeletionTimestamp = &deletion
	records[0].DeletionTimestamp = &deletion
	expect("Replace")
	// A source still waiting for its first publication can be cancelled
	// without first making a provider write.
	inventory.Owned[key] = Observation{s.UID, s.Version, []string{}}
	d = expect("Replace")
	if len(d.Active) != 0 || len(d.Retiring) != 1 {
		t.Fatal("last removal must retain an empty child")
	}
	s.Version, s.Active, s.Retiring = "9", d.Active, d.Retiring
	inventory.Sources[key] = s
	inventory.Owned[key] = Observation{s.UID, s.Version, nil}
	expect("Blocked")
	inventory.Owned[key] = Observation{s.UID, s.Version, []string{}}
	expect("Delete")
	delete(inventory.Sources, key)
	expect("Blocked")
	inventory.Owned[key] = Observation{Targets: []string{}}
	expect("Release")
	inventory.ValidUntil = now
	expect("Blocked")
}

func TestMovePreservesPriorSource(t *testing.T) {
	z := zone("example", "example.org")
	profile := evidence.Zone{Provider: "example", InstallationID: installation, Domain: z.Spec.Domain, AccountID: strings.Repeat("a", 32), ZoneID: strings.Repeat("1", 32)}
	r := record("first", "new.example.org", "192.0.2.1")
	r.Finalizers = []string{"dns.chomage.dev/publication"}
	r.Generation = 2
	old := Key{string(z.UID), "old.example.org", "A"}
	next := Key{string(z.UID), r.Spec.Domain, "A"}
	src := Source{Namespace: profile.Namespace(), Name: profile.ChildName(old.Domain, old.Type), UID: "old", Version: "1",
		Active: []Member{{r.Name, string(r.UID), 1, r.Spec.Value}}}
	i := Snapshot{ValidUntil: now.Add(time.Minute), Bindings: map[string]Binding{string(z.UID): {now.Add(time.Minute), z.Generation, profile}},
		Sources: map[Key]Source{old: src}, Owned: map[Key]Observation{
			old: {src.UID, src.Version, Targets(src.Active)}, next: {Targets: []string{}},
		}}
	compare := func() Difference { return Compare(installation, []api.DNSZone{z}, []api.DNSRecord{r}, i, now) }
	add := compare()
	if add.Action != "Create" || add.Key != next {
		t.Fatal("did not establish replacement first", add)
	}
	src.Name, src.UID, src.Active = profile.ChildName(next.Domain, next.Type), "new", add.Active
	i.Sources[next] = src
	if compare().Action != "Blocked" {
		t.Fatal("source alone confirmed the move")
	}
	i.Owned[next] = Observation{src.UID, src.Version, Targets(src.Active)}
	if Verified(r, Build(installation, []api.DNSZone{z}, []api.DNSRecord{r}), i, now) {
		t.Fatal("verified before withdrawal")
	}
	if d := compare(); d.Action != "Replace" || d.Key != old || len(d.Retiring) != 1 || len(d.Active) != 0 {
		t.Fatal("expected conditional withdrawal of the old source", d)
	}
	// Interrupt just before withdrawing old and rename again. Neither
	// established source may disappear before the latest target converges.
	r.Generation++
	r.Spec.Domain = "third.example.org"
	third := Key{string(z.UID), r.Spec.Domain, "A"}
	i.Owned[third] = Observation{Targets: []string{}}
	if d := compare(); d.Action != "Create" || d.Key != third {
		t.Fatal("lost prior targets on second move", d)
	}
	src.Namespace = "declarations"
	i.Sources[next] = src
	if compare().Action != "Blocked" {
		t.Fatal("trusted a source in the declaration namespace")
	}
}

func TestIndependentBindings(t *testing.T) {
	a, b := zone("a", "example.org"), zone("b", "example.net")
	a.Spec.ZoneID, b.Spec.ZoneID = "shared", "shared"
	r := record("first", "www.example.org", "192.0.2.1")
	r.Spec.Zone = a.Name
	expiry := now.Add(time.Minute)
	binding := func(z api.DNSZone, account string) Binding {
		return Binding{expiry, z.Generation, evidence.Zone{Provider: z.Spec.Provider, InstallationID: installation, Domain: z.Spec.Domain, AccountID: account, ZoneID: z.Spec.ZoneID}}
	}
	obs := Snapshot{ValidUntil: expiry, Bindings: map[string]Binding{string(a.UID): binding(a, "one")}, Sources: map[Key]Source{}, Owned: map[Key]Observation{}}
	check := func(want string) {
		t.Helper()
		d := Compare(installation, []api.DNSZone{a, b}, []api.DNSRecord{r}, obs, now)
		if d.Action != want {
			t.Fatalf("want %s, got %+v", want, d)
		}
	}
	check("Protect") // an independent provider read is missing
	b.Spec.Domain = a.Spec.Domain
	check("Blocked") // the same apex could refer to the same destination
	obs.Bindings[string(b.UID)] = binding(b, "two")
	check("Protect")
	obs.Bindings[string(b.UID)] = binding(b, "one")
	check("Blocked")
}

func TestIndependentOwners(t *testing.T) {
	z := zone("example", "example.org")
	bad := record("bad", "bad.example.org", "invalid")
	good := record("good", "good.example.org", "192.0.2.1")
	expiry := now.Add(time.Minute)
	profile := evidence.Zone{Provider: z.Spec.Provider, InstallationID: installation, Domain: z.Spec.Domain, AccountID: "acct", ZoneID: "zone"}
	obs := Snapshot{ValidUntil: expiry, Bindings: map[string]Binding{string(z.UID): {expiry, z.Generation, profile}}, Sources: map[Key]Source{}, Owned: map[Key]Observation{}}
	if d := Compare(installation, []api.DNSZone{z}, []api.DNSRecord{bad, good}, obs, now); d.Action != "Protect" || d.UID != string(good.UID) {
		t.Fatal("independent owner blocked", d)
	}
}

func TestSwapRetainsOldAnswersUntilBothArrive(t *testing.T) {
	z := zone("example", "example.org")
	zones := []api.DNSZone{z}
	profile := evidence.Zone{Provider: z.Spec.Provider, InstallationID: installation, Domain: z.Spec.Domain, AccountID: "acct", ZoneID: "zone"}
	expiry := now.Add(time.Minute)
	obs := Snapshot{ValidUntil: expiry, Bindings: map[string]Binding{string(z.UID): {expiry, z.Generation, profile}}, Sources: map[Key]Source{}, Owned: map[Key]Observation{}}
	records := []api.DNSRecord{record("a", "a.example.org", "192.0.2.1"), record("b", "b.example.org", "192.0.2.2")}
	for i := range records {
		r := &records[i]
		r.Finalizers = []string{"dns.chomage.dev/publication"}
		key := Key{string(z.UID), r.Spec.Domain, "A"}
		obs.Sources[key] = Source{Namespace: profile.Namespace(), Name: profile.ChildName(key.Domain, key.Type), UID: r.Name, Version: "1", Active: []Member{{r.Name, string(r.UID), r.Generation, r.Spec.Value}}}
		obs.Owned[key] = Observation{r.Name, "1", []string{r.Spec.Value}}
		r.Generation++
	}
	records[0].Spec.Domain, records[1].Spec.Domain = records[1].Spec.Domain, records[0].Spec.Domain
	for step := 0; step < 10; step++ {
		d := Compare(installation, zones, records, obs, now)
		if d.Action == "Converged" {
			p := Build(installation, zones, records)
			if !Verified(records[0], p, obs, now) || !Verified(records[1], p, obs, now) {
				t.Fatal("unverified swap")
			}
			return
		}
		if d.Action != "Replace" && d.Action != "Acknowledge" {
			t.Fatal(d)
		}
		src := obs.Sources[d.Key]
		src.Active, src.Retiring = d.Active, d.Retiring
		src.Version += "1"
		obs.Sources[d.Key] = src
		for _, r := range records {
			present := false
			for _, source := range obs.Sources {
				present = present || slices.Contains(Targets(source.Active), r.Spec.Value)
			}
			if !present {
				t.Fatal("dropped answer during swap")
			}
		}
		if Compare(installation, zones, records, obs, now).Action != "Blocked" {
			t.Fatal("advanced without provider proof")
		}
		obs.Owned[d.Key] = Observation{src.UID, src.Version, Targets(src.Active)}
	}
	t.Fatal("cyclic move failed to converge")
}

func TestReconstructMultipleSetsBeforePublication(t *testing.T) {
	z := zone("example", "example.org")
	profile := evidence.Zone{Provider: "example", InstallationID: installation, Domain: z.Spec.Domain, AccountID: z.Name, ZoneID: z.Spec.Domain}
	records := []api.DNSRecord{record("first", "a.example.org", "192.0.2.1"), record("second", "b.example.org", "192.0.2.2")}
	zones := []api.DNSZone{z}
	snapshot := Snapshot{ValidUntil: now.Add(time.Minute), Bindings: map[string]Binding{string(z.UID): {now.Add(time.Minute), z.Generation, profile}}, Recovery: map[Key]bool{}, Sources: map[Key]Source{}, Owned: map[Key]Observation{}}
	for n := range records {
		records[n].Finalizers = []string{"dns.chomage.dev/publication"}
		snapshot.Recovery[Key{string(z.UID), records[n].Spec.Domain, "A"}] = true
	}
	for range records {
		d := Compare(installation, zones, records, snapshot, now)
		if d.Action != "Create" {
			t.Fatal("blocked reconstruction", d)
		}
		snapshot.Sources[d.Key] = Source{Namespace: profile.Namespace(), Name: profile.ChildName(d.Key.Domain, d.Key.Type), UID: d.Key.Domain, Version: "1", Active: d.Active}
	}
	if Verified(records[0], Build(installation, zones, records), snapshot, now) || Compare(installation, zones, records, snapshot, now).Action != "Blocked" {
		t.Fatal("staging claimed publication")
	}
}
