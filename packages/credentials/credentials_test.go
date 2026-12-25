package credentials

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"maps"
	"testing"
	"time"

	"filippo.io/age"
	apiext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	v1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/validation"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic/fake"
	ktest "k8s.io/client-go/testing"

	"github.com/theking90000/chomage/base"
	auth "github.com/theking90000/chomage/packages/authorization"
	crypto "github.com/theking90000/chomage/packages/cryptography"
)

var (
	now     = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	window  = auth.Window{Earliest: now, Latest: now}
	version = Version{"home", "owner/access", "key-1", "plan-1"}
)

func TestDefinitions(t *testing.T) {
	for _, name := range []string{"deliveries", "keys"} {
		data, err := definitions.ReadFile("crds/" + name + ".yaml")
		var def v1.CustomResourceDefinition
		if err != nil || yaml.UnmarshalStrict(data, &def) != nil {
			t.Fatal(name)
		}
		v1.SetDefaults_CustomResourceDefinition(&def)
		var internal apiext.CustomResourceDefinition
		if err = v1.Convert_v1_CustomResourceDefinition_To_apiextensions_CustomResourceDefinition(&def, &internal, nil); err != nil {
			t.Fatal(err)
		}
		if errs := validation.ValidateCustomResourceDefinition(t.Context(), &internal); len(errs) > 0 {
			t.Fatal(name, errs)
		}
	}
}

func authority(t *testing.T) *auth.Policy {
	root := func(who string, c auth.Capability) auth.Root {
		return auth.Root{ID: who, Grant: auth.Grant{Subject: who, Use: true, Capability: &c}}
	}
	set := auth.ApprovalSet{Scope: "home", Issuer: "root", Revision: 1, Grants: []auth.Root{
		root("consumer", version.Receive()), root("custodian", version.Open("handle")), root("importer", version.Provision()),
	}}
	body, _ := json.Marshal(set)
	p, err := (auth.Source{Publisher: "root"}).VerifyPolicy(t.Context(), "home", auth.Document{Publisher: "root", Bytes: body})
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func live(p *auth.Policy, who string, c auth.Capability) auth.Evidence {
	return auth.Evidence{Scope: "home", Time: window, Policy: p, Complete: true, Mandatory: auth.Allowed,
		Intent: &auth.Intent{Recipient: who, Capability: c, Session: "session"}}
}

func opener(t *testing.T) (crypto.Opener, string) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)
	key, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal("identity")
	}
	pin := key.Recipient().String()
	o, err := crypto.LoadOpener(ctx, "home", pin, []crypto.Binding{version.Binding()}, func(context.Context) ([]byte, error) { return []byte(key.String()), nil })
	if err != nil {
		t.Fatal("loader")
	}
	t.Cleanup(o.Close)
	return o, pin
}

func pass(t *testing.T, r base.Reconciler, want base.State) {
	t.Helper()
	got, err := r.Reconcile(t.Context())
	if err != nil || got.State != want {
		t.Fatalf("expected state %d, got %d, error %v", want, got.State, err)
	}
}

type publisher struct {
	record Reservation
	close  bool
}

func (p *publisher) Read(context.Context, Version) (Reservation, error) { return p.record, nil }
func (p *publisher) Publish(_ context.Context, old Reservation, k Key) error {
	if p.close {
		p.record.Abandoned = true
	}
	if old == p.record {
		p.record.Committed = &k
		p.record.Revision = "2"
	}
	return io.ErrUnexpectedEOF
}

func TestEnrollment(t *testing.T) {
	o, pin := opener(t)
	_, online := opener(t)
	expected := Reservation{Version: version, Attempt: "new", Producer: "importer", Revision: "1", Recovery: pin, Online: online}
	store := &publisher{record: expected}
	material := []byte(rand.Text())
	n := 0
	p := authority(t)
	enrollment := Enrollment{Expected: expected, Store: store,
		Authorize: func(context.Context, Reservation) (auth.Evidence, error) {
			return live(p, "importer", version.Provision()), nil
		},
		Import: func(context.Context) ([]byte, error) { n++; return bytes.Clone(material), nil },
	}
	pass(t, enrollment, base.Pending)
	pass(t, enrollment, base.Converged)
	if n != 1 {
		t.Fatal("regenerated material")
	}
	if err := Recover(t.Context(), version, *store.record.Committed, o, func(b []byte) error {
		if !bytes.Equal(b, material) {
			t.Fatal("unexpected recovered material")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	store.record = Reservation{}
	pass(t, enrollment, base.Unknown)
	if n != 1 {
		t.Fatal("issued from missing history")
	}
	store.record = expected
	store.close = true
	pass(t, enrollment, base.Blocked)
	if store.record.Committed != nil {
		t.Fatal("published after abandonment")
	}
	pass(t, enrollment, base.Blocked)
}

type fixture struct {
	api              *fake.FakeDynamicClient
	release          Release
	data             []byte
	request          *Recipient
	custodian        Custodian
	writes, accepted int
	time             auth.Window
}

func setup(t *testing.T) *fixture {
	o, pin := opener(t)
	f := &fixture{data: []byte(rand.Text()), time: window}
	sealed, err := crypto.Seal(t.Context(), version.Binding(), f.data, pin)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(sealed)
	digest := hex.EncodeToString(sum[:])
	p := authority(t)
	c := version.Receive()
	r := Release{Version: version, Sources: Sources{"domain", "publisher", "verifier", "provider"},
		Principal: "consumer", Session: "session", Releaser: "custodian", Handle: "handle",
		Receiver: live(p, "consumer", c), Opening: live(p, "custodian", version.Open("handle"))}
	op, owner, holder := auth.Endpoint{Capability: &c}, auth.Endpoint{Ref: version.Owner}, auth.Endpoint{Ref: r.Principal}
	fact := func(by, rel string, s, o auth.Endpoint, inputs map[string]string) auth.Observation {
		return auth.Observation{By: by, Relationship: auth.Relationship{Subject: s, Relation: apiVersion + "/" + rel, Object: o},
			Status: auth.Status{State: "Present", Inputs: inputs, ValidUntil: "2030-01-01T01:00:00Z"}, Current: maps.Clone(inputs)}
	}
	r.Receiver.Facts = []auth.Observation{
		fact("domain", "selected", op, owner, map[string]string{"account": "account", "credential": "id"}),
		fact("publisher", "committed", op, owner, map[string]string{"account": "account", "credential": "id", "custody": "plan-1", "sealed": digest}),
		fact("verifier", "assigned", holder, op, map[string]string{"session": "session", "assignment": "1", "account": "account"}),
		fact("provider", "withinScope", holder, op, map[string]string{"credential": "id", "account": "account", "assignment": "1", "sealed": digest}),
	}
	f.release = r
	ns := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Namespace"}}
	ns.SetName("vault")
	ns.SetUID("vault-uid")
	key := &unstructured.Unstructured{Object: map[string]any{"apiVersion": apiVersion, "kind": "Key",
		"spec": map[string]any{"owner": version.Owner, "sealed": base64.StdEncoding.EncodeToString(sealed)}}}
	key.SetNamespace("vault")
	key.SetName(version.Name)
	key.SetUID("key-uid")
	key.SetResourceVersion("4")
	api := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{deliveries: "DeliveryList"}, ns)
	// The fake guesses "keies" for Key. Use the actual CRD plural.
	if err := api.Tracker().Create(keys, key, "vault"); err != nil {
		t.Fatal("seed key")
	}
	f.api = api
	// Simulate a committed write followed by loss of the acknowledgement.
	api.PrependReactor("create", "deliveries", func(a ktest.Action) (bool, runtime.Object, error) {
		obj := a.(ktest.CreateAction).GetObject().(*unstructured.Unstructured)
		if _, ok := obj.Object["status"]; ok {
			t.Fatal("submitted response")
		}
		obj.SetUID("request-1")
		obj.SetResourceVersion("1")
		obj.SetCreationTimestamp(metav1.NewTime(now))
		if err := api.Tracker().Create(deliveries, obj, "vault"); err != nil {
			t.Fatal("create")
		}
		return true, nil, io.ErrUnexpectedEOF
	})
	api.PrependReactor("update", "deliveries", func(a ktest.Action) (bool, runtime.Object, error) {
		obj := a.(ktest.UpdateAction).GetObject().(*unstructured.Unstructured)
		if a.GetSubresource() != "status" || obj.GetUID() != "request-1" || obj.GetResourceVersion() != "1" {
			t.Fatal("unconditional write")
		}
		f.writes++
		obj.SetResourceVersion("2")
		if err := api.Tracker().Update(deliveries, obj, "vault"); err != nil {
			t.Fatal("update")
		}
		return true, nil, io.ErrUnexpectedEOF
	})
	collection := Collection{API: api, Scope: "home", Namespace: "vault", UID: "vault-uid",
		Authenticate: func(_ context.Context, q Request) (Assignment, error) {
			return Assignment{Request: q, Principal: "consumer", Session: "session", Releaser: "custodian", Time: f.time, Until: now.Add(time.Hour), Cleanup: auth.Allowed}, nil
		},
		Observe: func(context.Context, Assignment) (Release, error) { return f.release, nil }}
	f.custodian = Custodian{collection, "custodian", "handle", o}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)
	f.request, err = NewRecipient(ctx, collection, version, "consumer", "session", "custodian", func(data []byte) error {
		f.accepted++
		if !bytes.Equal(data, f.data) {
			t.Fatal("wrong delivery")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.request.Close)
	pass(t, f.request, base.Pending)
	return f
}

func TestDelivery(t *testing.T) {
	f := setup(t)
	pass(t, f.request, base.Blocked)
	pass(t, f.custodian, base.Pending)
	f.custodian.Opener.Close()
	pass(t, f.custodian, base.Converged)
	pass(t, f.request, base.Pending)
	pass(t, f.request, base.Converged)
	if f.writes != 1 || f.accepted != 1 {
		t.Fatal("repeated disclosure")
	}
	f.time = auth.Window{Earliest: now.Add(10 * time.Minute), Latest: now.Add(10 * time.Minute)}
	pass(t, f.custodian, base.Pending)
	pass(t, f.custodian, base.Converged)
	if _, err := f.api.Resource(keys).Namespace("vault").Get(t.Context(), version.Name, metav1.GetOptions{}); err != nil {
		t.Fatal("recovery key deleted")
	}
}

func TestWithhold(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*fixture)
		want   base.State
	}{
		{"receive", func(f *fixture) { f.release.Receiver.Mandatory = auth.Blocked }, base.Blocked},
		{"open", func(f *fixture) { f.release.Opening.Mandatory = auth.Blocked }, base.Blocked},
		{"locked", func(f *fixture) { f.custodian.Opener.Close() }, base.Blocked},
		{"different assignment", func(f *fixture) {
			p := &f.release.Receiver.Facts[3]
			p.Inputs["assignment"] = "2"
			p.Current = maps.Clone(p.Inputs)
		}, base.Unknown},
		{"stale evidence", func(f *fixture) { f.release.Receiver.Facts[0].Current = nil }, base.Unknown},
		{"time uncertainty", func(f *fixture) { f.time.Latest = now.Add(10 * time.Minute) }, base.Unknown},
		{"replacement", func(f *fixture) { f.release.Principal = "other" }, base.Unknown},
		{"revoked during opening", func(f *fixture) {
			n := 0
			f.custodian.Observe = func(context.Context, Assignment) (Release, error) {
				n++
				r := f.release
				if n == 2 {
					r.Receiver.Mandatory = auth.Blocked
				}
				return r, nil
			}
		}, base.Blocked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			tc.change(f)
			pass(t, f.custodian, tc.want)
			if f.writes != 0 || f.accepted != 0 {
				t.Fatal("unauthorized response")
			}
		})
	}
}

func TestSessionReplacement(t *testing.T) {
	f := setup(t)
	pass(t, f.custodian, base.Pending)
	a := f.request.assignment
	api := f.api.Resource(deliveries).Namespace("vault")
	obj, err := api.Get(t.Context(), a.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal("missing request")
	}
	obj.SetUID("replacement")
	if err = f.api.Tracker().Update(deliveries, obj, "vault"); err != nil {
		t.Fatal("replace request")
	}
	pass(t, f.request, base.Blocked)
	if f.accepted != 0 {
		t.Fatal("adopted a different delivery")
	}
	result, err := f.request.Withdraw(t.Context())
	if err != nil || result.State != base.Blocked {
		t.Fatal("deleted replacement")
	}
}

func TestCancellationBeforePublication(t *testing.T) {
	f := setup(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	n := 0
	f.custodian.Observe = func(context.Context, Assignment) (Release, error) {
		n++
		if n == 2 {
			cancel()
		}
		return f.release, nil
	}
	if _, err := f.custodian.Reconcile(ctx); err == nil || f.writes != 0 {
		t.Fatal("late publication")
	}
}

func TestLocalHandoff(t *testing.T) {
	f := setup(t)
	obj, err := f.api.Resource(keys).Namespace("vault").Get(t.Context(), version.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal("missing key")
	}
	sealed, _, _ := unstructured.NestedString(obj.Object, "spec", "sealed")
	seen := 0
	output := func(b []byte) error {
		seen++
		if !bytes.Equal(b, f.data) {
			t.Fatal("wrong local handoff")
		}
		return nil
	}
	observe := func(context.Context) (Release, Key, error) { return f.release, Key{version.Owner, sealed}, nil }
	got, err := Local(t.Context(), f.custodian.Opener, observe, output)
	if err != nil || got.State != base.Converged || seen != 1 {
		t.Fatal("local release failed")
	}
	f.release.Receiver.Mandatory = auth.Blocked
	got, err = Local(t.Context(), f.custodian.Opener, observe, output)
	if err != nil || got.State != base.Blocked || seen != 1 {
		t.Fatal("unauthorized local handoff")
	}
}
