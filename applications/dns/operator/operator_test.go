package operator

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	"github.com/theking90000/chomage/applications/dns/api"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestUnavailableWriter(t *testing.T) {
	const prefix = "/apis/dns.chomage.dev/v1/namespaces/chomage-apps/"
	const installation = "e6d51aa7-9c2e-4441-8c43-495a53ce720b"
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	saved := map[string]string{"dnszones": "{}", "dnsrecords": "{}"}
	writes := 0
	var partial, replaced bool
	stub := roundTrip(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "restrictedworkloads") {
			return nil, fmt.Errorf("offline")
		}
		path := strings.TrimPrefix(req.URL.Path, prefix)
		plural, _, _ := strings.Cut(path, "/")
		kind, spec := "DNSZone", `{"provider":"cloudflare","domain":"example.org","key":"opaque-example"}`
		switch plural {
		case "dnszones":
		case "dnsrecords":
			kind, spec = "DNSRecord", `{"type":"A","domain":"www.example.org","value":"192.0.2.1"}`
		default:
			t.Fatal("unexpected resource", req.URL.Path)
		}
		item := func() string {
			return fmt.Sprintf(`{"apiVersion":"dns.chomage.dev/v1","kind":%q,"metadata":{"name":"example","namespace":"chomage-apps","uid":%q,"resourceVersion":"42","generation":2,"finalizers":["dns.chomage.dev/publication"]},"spec":%s,"status":%s}`, kind, plural, spec, saved[plural])
		}
		code := 200
		var body string
		switch {
		case req.Method == "GET" && path == plural:
			token := ""
			if partial && plural == "dnszones" {
				token = "next"
			}
			body = fmt.Sprintf(`{"apiVersion":"dns.chomage.dev/v1","kind":%q,"metadata":{"resourceVersion":"43","continue":%q},"items":[%s]}`, kind+"List", token, item())
		case req.Method == "PATCH" && path == plural+"/example/status":
			writes++
			var patch []struct {
				Op, Path string
				Value    json.RawMessage
			}
			if json.NewDecoder(req.Body).Decode(&patch) != nil || len(patch) != 3 ||
				patch[0].Op != "test" || patch[0].Path != "/metadata/uid" || string(patch[0].Value) != fmt.Sprintf("%q", plural) ||
				patch[1].Op != "test" || patch[1].Path != "/metadata/resourceVersion" || string(patch[1].Value) != `"42"` ||
				patch[2].Op != "add" || patch[2].Path != "/status" {
				t.Fatal("expected conditional status patch")
			}
			if replaced {
				code, body = 409, `{"apiVersion":"v1","kind":"Status","status":"Failure","reason":"Conflict","code":409}`
				break
			}
			saved[plural] = string(patch[2].Value)
			body = item()
		default:
			t.Fatal("unexpected Kubernetes operation", req.Method, path)
		}
		return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	client, err := dynamic.NewForConfig(&rest.Config{Host: "https://kubernetes.invalid", Transport: stub, QPS: -1})
	if err != nil {
		t.Fatal(err)
	}
	run := func() error {
		now = now.Add(time.Minute)
		i, err := observe(t.Context(), client, installation, now)
		if e := i.report(t.Context(), client, now, err != nil); e != nil {
			return e
		}
		return err
	}
	read := func() api.Status {
		var status api.Status
		if err := json.Unmarshal([]byte(saved["dnsrecords"]), &status); err != nil {
			t.Fatal(err)
		}
		return status
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	status := read()
	if status.ObservedGeneration != 2 || status.Conditions[0].Reason != "EvidenceUnavailable" || status.Conditions[0].Status != "Unknown" ||
		status.Proposal == nil || status.Proposal.ZoneUID != "dnszones" || status.Proposal.Targets[0] != "192.0.2.1" {
		t.Fatalf("unverified proposal was misreported: %#v", status)
	}
	if err := run(); err != nil || writes != 2 {
		t.Fatal("second pass wrote unchanged status", err, writes)
	}
	partial = true
	if run() == nil || read().Proposal != nil || read().Conditions[0].Status != "Unknown" || writes != 3 {
		t.Fatal("partial list was authoritative")
	}
	partial, replaced = false, true
	if run() == nil || writes != 4 || read().Conditions[0].Status != "Unknown" {
		t.Fatal("retried a stale write after replacement")
	}
	replaced = false
	if err := run(); err != nil || writes != 5 || read().Proposal == nil {
		t.Fatal("did not recover from fresh lists", err)
	}
}
