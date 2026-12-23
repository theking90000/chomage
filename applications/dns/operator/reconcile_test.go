package operator

import (
	"bytes"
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
	"github.com/theking90000/chomage/applications/dns/evidence"
)

// Drive the real dynamic client. The provider changes only when the test
// observes a permit for the exact revision and explicitly simulates a sync.
func TestPublication(t *testing.T) {
	t.Setenv("EXTERNAL_DNS_IMAGE", writerImage)
	now := time.Now().UTC().Truncate(time.Second)
	profile := sourceZone()
	id := profile.InstallationID
	z := api.DNSZone{ObjectMeta: metav1.ObjectMeta{Name: "example", UID: "zone", Namespace: api.Namespace, ResourceVersion: "1", Generation: 1, Finalizers: []string{finalizer}}, Spec: api.ZoneSpec{Provider: profile.Provider, Domain: profile.Domain, Key: "opaque-example"}}
	w := fixtureWriter(id, z, profile, now)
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
		case strings.Contains(path, "/restrictedworkloads/"):
			target = w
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
	run := func() error {
		refs := []sourceRevision{}
		if child != nil {
			refs = append(refs, sourceRevision{child.GetName(), string(child.GetUID()), child.GetResourceVersion()})
		}
		o := observation{permit: permit{WriterUID: string(w.GetUID()), Generation: w.GetGeneration(), KeyUID: "credential", KeyRevision: "v1", Revision: strconv.Itoa(revision), Sources: refs, ValidUntil: now.Add(45 * time.Second)}, Complete: true, Zone: profile, ObservedAt: now, Records: []evidence.Set{}}
		if len(answers) > 0 {
			marker := profile.MarkerValue(domain, "A")
			if foreign {
				marker = "foreign"
			}
			o.Records = []evidence.Set{{Domain: domain, Type: "A", Targets: answers}, {Domain: evidence.MarkerName(domain, "A"), Type: "TXT", Targets: []string{marker}}}
		}
		var raw map[string]any
		if err := json.Unmarshal(encode(o), &raw); err != nil {
			t.Fatal(err)
		}
		w.Object["status"].(map[string]any)["observation"] = raw
		_, err := Reconcile(t.Context(), c, id, now)
		return err
	}
	step := func() {
		t.Helper()
		if err := run(); err != nil {
			t.Fatal(err)
		}
	}
	sync := func(want ...string) {
		t.Helper()
		var permit permit
		if json.Unmarshal([]byte(w.GetAnnotations()[permitKey]), &permit) != nil || permit.Revision != strconv.Itoa(revision) || len(permit.Sources) != 1 || permit.Sources[0].Version != child.GetResourceVersion() {
			t.Fatal("missing or stale permit", revision, w.GetAnnotations())
		}
		_, src, err := decodeSource(child, profile, string(z.UID))
		if err != nil {
			t.Fatal(err)
		}
		answers = nil
		for _, m := range src.Active {
			answers = append(answers, m.Value)
		}
		if !slices.Equal(answers, want) {
			t.Fatal("wrong sync", answers)
		}
		revision++
		step() // revoke consumed permit
	}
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
	// A surviving marker is not authority to adopt a missing source.
	child = nil
	step()
	if child != nil || ready() || w.GetAnnotations()[permitKey] != "" {
		t.Fatal("unapproved recovery")
	}
	w.Object["status"].(map[string]any)["binding"].(map[string]any)["recoveryRevision"] = strconv.Itoa(revision)
	step()
	if child == nil {
		t.Fatal("source not reconstructed")
	}
	step()
	if !ready() || w.GetAnnotations()[permitKey] != "" {
		t.Fatal("recovery unexpectedly changed provider")
	}
	answers = []string{"192.0.2.9"}
	revision++
	foreign = true
	step()
	if ready() || w.GetAnnotations()[permitKey] != "" {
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
