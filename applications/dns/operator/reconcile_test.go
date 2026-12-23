package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	patch "gopkg.in/evanphx/json-patch.v4"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	"github.com/theking90000/chomage/applications/dns/api"
	"github.com/theking90000/chomage/applications/dns/operator/evidence"
	"github.com/theking90000/chomage/applications/dns/operator/plan"
)

// Use the real dynamic client and simulate the ExternalDNS provider boundary.
func TestPublication(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	profile := sourceZone()
	id := profile.InstallationID
	z := api.DNSZone{ObjectMeta: metav1.ObjectMeta{Name: "example", UID: "zone", Namespace: api.Namespace, ResourceVersion: "1", Generation: 1, Finalizers: []string{finalizer}}, Spec: api.ZoneSpec{Provider: profile.Provider, Domain: profile.Domain, Key: "opaque-example"}}
	w := writer{directory: t.TempDir()}
	if err := os.WriteFile(filepath.Join(w.directory, z.Spec.Key), []byte(t.Name()), 0600); err != nil {
		t.Fatal(err)
	}
	ns := &unstructured.Unstructured{}
	ns.SetAPIVersion("v1")
	ns.SetKind("Namespace")
	ns.SetName(profile.Namespace())
	ns.SetUID("ns")
	ns.SetAnnotations(map[string]string{ownerAnnotation: profile.OwnerID()})
	domain := "www.example.org"
	r := api.DNSRecord{ObjectMeta: metav1.ObjectMeta{Name: "web", UID: "record", Namespace: api.Namespace, ResourceVersion: "2", Generation: 1}, Spec: api.RecordSpec{Domain: domain, Type: "A", Value: "192.0.2.1"}}
	encode := func(v any) []byte {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	obj := func(kind string, m metav1.ObjectMeta, spec any) *unstructured.Unstructured {
		o := &unstructured.Unstructured{}
		if err := json.Unmarshal(encode(map[string]any{"apiVersion": "dns.chomage.dev/v1", "kind": kind, "metadata": m, "spec": spec}), o); err != nil {
			t.Fatal(err)
		}
		return o
	}
	zone, record := obj("DNSZone", z.ObjectMeta, z.Spec), obj("DNSRecord", r.ObjectMeta, r.Spec)
	var child *unstructured.Unstructured
	writes := 0
	lost := true
	stub := roundTrip(func(req *http.Request) (*http.Response, error) {
		path := req.URL.Path
		var target *unstructured.Unstructured
		var kind, version string
		switch {
		case strings.Contains(path, "/dnszones"):
			target, kind, version = zone, "DNSZone", "dns.chomage.dev/v1"
		case strings.Contains(path, "/dnsrecords"):
			target, kind, version = record, "DNSRecord", "dns.chomage.dev/v1"
		case path == "/api/v1/namespaces/"+profile.Namespace():
			target = ns
		case strings.Contains(path, "/dnsendpoints"):
			target, kind, version = child, "DNSEndpoint", endpointResource.GroupVersion().String()
		default:
			t.Fatal("unexpected resource", path)
		}
		var body any
		if req.Method != "GET" {
			writes++
		}
		switch req.Method {
		case "GET":
			if strings.HasSuffix(path, "/"+strings.ToLower(kind)+"s") {
				items := []any{}
				if target != nil {
					items = append(items, target)
				}
				body = map[string]any{"apiVersion": version, "kind": kind + "List", "metadata": map[string]string{"resourceVersion": "12"}, "items": items}
			} else {
				body = target
			}
		case "POST":
			if kind != "DNSEndpoint" || child != nil {
				t.Fatal("unexpected create", path)
			}
			child = &unstructured.Unstructured{}
			if err := json.NewDecoder(req.Body).Decode(child); err != nil {
				t.Fatal(err)
			}
			child.SetUID("endpoint")
			child.SetResourceVersion("3")
			body = child
			if lost {
				lost = false
				return nil, fmt.Errorf("response lost after commit")
			}
		case "PATCH":
			buf, _ := io.ReadAll(req.Body)
			p, err := patch.DecodePatch(buf)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := p.Apply(encode(target))
			if err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal(raw, target); err != nil {
				t.Fatal(err)
			}
			target.SetResourceVersion(strconv.Itoa(writes + 100))
			body = target
		case "DELETE":
			if kind != "DNSEndpoint" {
				t.Fatal("unexpected deletion", path)
			}
			child = nil
			body = map[string]string{"kind": "Status", "apiVersion": "v1", "status": "Success"}
		default:
			t.Fatal(req.Method, path)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(encode(body)))}, nil
	})
	c, err := dynamic.NewForConfig(&rest.Config{Host: "https://kubernetes.invalid", Transport: stub, QPS: -1})
	if err != nil {
		t.Fatal(err)
	}
	answers := []string{}
	revision := 0
	foreign := false
	w.read = func(ctx context.Context, want evidence.Zone, credential []byte) (evidence.Zone, []evidence.Set, string, error) {
		if want.Provider != profile.Provider || string(credential) != t.Name() {
			t.Fatal("wrong credential or provider")
		}
		var sets = []evidence.Set{}
		if len(answers) > 0 {
			marker := profile.MarkerValue(domain, "A")
			if foreign {
				marker = "foreign"
			}
			sets = []evidence.Set{{Domain: domain, Type: "A", Targets: answers}, {Domain: evidence.MarkerName(domain, "A"), Type: "TXT", Targets: []string{marker}}}
		}
		return profile, sets, strconv.Itoa(revision), nil
	}
	w.apply = func(ctx context.Context, zone evidence.Zone, credential []byte, rev string, before, after []evidence.Set) error {
		if child == nil || zone != profile || rev != strconv.Itoa(revision) || !slices.Equal(before[0].Targets, answers) || foreign {
			t.Fatal("unverified provider update")
		}
		_, src, err := decodeSource(child, profile, string(z.UID))
		if err != nil || !slices.Equal(after[0].Targets, plan.Targets(src.Active)) || !slices.Equal(after[1].Targets, pair(profile, plan.Key{Domain: domain, Type: "A"}, after[0].Targets)[1].Targets) {
			t.Fatal("wrong publication")
		}
		answers = after[0].Targets
		revision++
		return nil
	}
	run := func() error { _, err := w.reconcile(t.Context(), c, id, now); return err }
	step := func() {
		t.Helper()
		if err := run(); err != nil {
			t.Fatal(err)
		}
	}
	sync := func(want ...string) {
		t.Helper()
		if !slices.Equal(want, answers) {
			t.Fatal("wrong provider answers", answers)
		}
		step()
	}
	step() // pin external identity
	step() // protect
	if run() == nil || child == nil {
		t.Fatal("expected interrupted creation")
	}
	step()
	sync("192.0.2.1")
	step()
	ready := func() bool {
		var s api.Status
		if err := json.Unmarshal(encode(record.Object["status"]), &s); err != nil {
			t.Fatal(err)
		}
		return s.Zone != nil && s.Zone.ZoneID == profile.ZoneID && s.VerifiedUntil != nil && s.Conditions[0].Status == "True"
	}
	if !ready() {
		t.Fatal("missing publication proof", record.Object["status"])
	}
	count := writes
	step()
	if count != writes {
		t.Fatal("converged pass wrote", count, writes)
	}
	// Restore only an exact surviving set with the original owner.
	child = nil
	answers = []string{"192.0.2.9"}
	step()
	if child != nil || ready() || revision != 1 {
		t.Fatal("adopted mismatched recovery")
	}
	answers = []string{"192.0.2.1"}
	step()
	if child == nil {
		t.Fatal("source not reconstructed")
	}
	step()
	if !ready() || revision != 1 {
		t.Fatal("recovery unexpectedly changed provider")
	}
	answers = []string{"192.0.2.9"}
	revision++
	foreign = true
	step()
	if ready() || revision != 2 {
		t.Fatal("accepted foreign ownership")
	}
	foreign = false
	step()
	sync("192.0.2.1") // drift repair
	record.SetGeneration(2)
	record.Object["spec"].(map[string]any)["value"] = "192.0.2.5"
	step() // supersede this request before the writer publishes it
	record.SetGeneration(3)
	record.Object["spec"].(map[string]any)["value"] = "192.0.2.2"
	step()
	step()
	sync("192.0.2.2")
	step()
	step()
	if !ready() {
		t.Fatal("update not verified")
	}
	deleted := metav1.NewTime(now)
	record.SetDeletionTimestamp(&deleted)
	step()
	step()
	if len(record.GetFinalizers()) == 0 {
		t.Fatal("premature release")
	}
	sync()
	step()
	step()
	if child != nil || len(record.GetFinalizers()) != 0 {
		t.Fatal("withdrawal not verified")
	}
}
