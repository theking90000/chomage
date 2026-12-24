package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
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
	"github.com/theking90000/chomage/applications/dns/operator/plan"
)

// Exercise the real dynamic client with an isolated CRD source. Only the
// independent read-only evidence is simulated, never a provider write.
func TestDelegatedSource(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	profile := sourceZone()
	id := profile.InstallationID
	z := api.DNSZone{ObjectMeta: metav1.ObjectMeta{Name: "example", UID: "zone", Namespace: "declarations", ResourceVersion: "1", Generation: 1, Finalizers: []string{finalizer}}, Spec: api.ZoneSpec{Provider: profile.Provider, Domain: profile.Domain, Key: "opaque-example"}}
	domain := "www.example.org"
	r := api.DNSRecord{ObjectMeta: metav1.ObjectMeta{Name: "web", UID: "record", Namespace: "declarations", ResourceVersion: "2", Generation: 1}, Spec: api.RecordSpec{Domain: domain, Type: "A", Value: "192.0.2.1"}}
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
		case strings.HasPrefix(path, "/apis/dns.chomage.dev/v1/namespaces/declarations/dnszones"):
			target, kind, version = zone, "DNSZone", "dns.chomage.dev/v1"
		case strings.HasPrefix(path, "/apis/dns.chomage.dev/v1/namespaces/declarations/dnsrecords"):
			target, kind, version = record, "DNSRecord", "dns.chomage.dev/v1"
		case strings.HasPrefix(path, "/apis/externaldns.k8s.io/v1alpha1/namespaces/"+profile.Namespace()+"/dnsendpoints"):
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
	key := plan.Key{ZoneUID: string(z.UID), Domain: domain, Type: "A"}
	expiry := now.Add(time.Minute)
	answers := []string{}
	d := controller{namespace: "declarations", installationID: id}
	d.evidence = func(context.Context, []api.DNSZone, []api.DNSRecord) (plan.Snapshot, error) {
		data := plan.Observation{Targets: answers}
		if child != nil {
			data.UID = string(child.GetUID())
			data.Version = child.GetResourceVersion()
		}
		return plan.Snapshot{ValidUntil: expiry, Bindings: map[string]plan.Binding{key.ZoneUID: {Generation: z.Generation, Zone: profile, ValidUntil: expiry}}, Owned: map[plan.Key]plan.Observation{key: data}}, nil
	}
	run := func() error { _, err := d.reconcile(t.Context(), c, now); return err }
	step := func() {
		t.Helper()
		if err := run(); err != nil {
			t.Fatal(err)
		}
	}
	source := func(want ...string) {
		t.Helper()
		_, src, err := decodeSource(child, profile, key.ZoneUID)
		if err != nil || !slices.Equal(plan.Targets(src.Active), want) {
			t.Fatal("unexpected source", src, err)
		}
	}
	ready := func() bool {
		var status api.Status
		if err := json.Unmarshal(encode(record.Object["status"]), &status); err != nil {
			t.Fatal(err)
		}
		return len(status.Conditions) == 1 && status.Conditions[0].Status == "True" && status.VerifiedUntil != nil
	}
	step() // protect the record
	if run() == nil || child == nil {
		t.Fatal("expected interrupted creation")
	}
	source("192.0.2.1")
	child.Object["status"] = map[string]any{"observedGeneration": int64(1)}
	step()
	if ready() {
		t.Fatal("source acknowledgement claimed publication")
	}
	answers = []string{"192.0.2.1"}
	step()
	if !ready() {
		t.Fatal("missing verified status")
	}
	count := writes
	step()
	if count != writes {
		t.Fatal("wrote after convergence")
	}
	record.SetGeneration(2)
	record.Object["spec"].(map[string]any)["value"] = "192.0.2.2"
	step()
	source("192.0.2.2")
	answers = []string{"192.0.2.2"}
	step() // acknowledge retired contribution
	step()
	if !ready() {
		t.Fatal("update not verified")
	}
	deleted := metav1.NewTime(now)
	record.SetDeletionTimestamp(&deleted)
	step()
	source()
	child.Object["status"] = map[string]any{"observedGeneration": int64(3)}
	step()
	if child == nil || len(record.GetFinalizers()) == 0 {
		t.Fatal("premature cleanup")
	}
	answers = nil // unknown, not absence
	step()
	if child == nil || len(record.GetFinalizers()) == 0 {
		t.Fatal("unknown was treated as absence")
	}
	answers = []string{}
	step()
	step()
	if child != nil || len(record.GetFinalizers()) != 0 {
		t.Fatal("verified withdrawal not completed")
	}
}
