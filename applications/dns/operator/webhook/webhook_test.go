package webhook

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/theking90000/chomage/applications/dns/operator/evidence"
)

func TestWebhook(t *testing.T) {
	z := evidence.Zone{Provider: "hosted", Domain: "example.org", InstallationID: "e6d51aa7-9c2e-4441-8c43-495a53ce720b", ZoneID: "zone", AccountID: "account"}
	data := evidence.Set{Domain: "www.example.org", Type: "A", Targets: []string{"192.0.2.1"}}
	marker := evidence.Set{Domain: evidence.MarkerName(data.Domain, data.Type), Type: "TXT", Targets: []string{z.MarkerValue(data.Domain, data.Type)}}
	before := []evidence.Set{data, marker}
	after := slices.Clone(before)
	after[0].Targets = []string{"192.0.2.2"}
	posted := make(chan changes, 2)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != media {
			w.WriteHeader(403)
			return
		}
		w.Header().Set("Content-Type", media)
		switch r.Method + " " + r.URL.Path {
		case "GET /":
			io.WriteString(w, `{"include":["example.org"]}`)
		case "GET /records":
			json.NewEncoder(w).Encode(before)
		case "POST /adjustendpoints":
			io.Copy(w, r.Body)
		case "POST /records":
			var delta changes
			if json.NewDecoder(r.Body).Decode(&delta) != nil {
				w.WriteHeader(400)
				return
			}
			posted <- delta
			w.WriteHeader(204)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	prev := client.Transport
	client.Transport = srv.Client().Transport
	defer func() { client.Transport = prev }()
	b := binding{z, srv.URL}
	inv, err := b.observe(t.Context())
	if err != nil || inv.zone != z || len(inv.rows) != 2 || inv.revision == "" {
		t.Fatal("lookup", err)
	}
	revision := inv.revision
	if b.apply(t.Context(), "stale", before, after) == nil || b.apply(t.Context(), revision, after, before) == nil || len(posted) != 0 {
		t.Fatal("stale update")
	}
	if err := b.apply(t.Context(), revision, before, after); err != nil || len(posted) != 1 {
		t.Fatal("update", err)
	}
	d := <-posted
	if len(d.Create)+len(d.Delete) != 0 || len(d.UpdateOld) != 1 || len(d.UpdateNew) != 1 || !slices.Equal(d.UpdateNew[0].Targets, after[0].Targets) {
		t.Fatal("unexpected changes")
	}
}

// Optional smoke check against the actual pinned executable. No cluster,
// provider account or network service is required.
func TestExternalDNS(t *testing.T) {
	binary := os.Getenv("EXTERNAL_DNS_TEST_BINARY")
	if binary == "" {
		t.Skip("set EXTERNAL_DNS_TEST_BINARY to the pinned binary")
	}
	z := evidence.Zone{Provider: "inmemory", Domain: "example.org", InstallationID: "e6d51aa7-9c2e-4441-8c43-495a53ce720b", ZoneID: "example.org", AccountID: "test"}
	key, _ := json.Marshal(credential{z.Provider, z.Domain, z.AccountID, z.ZoneID, map[string]string{"EXTERNAL_DNS_INMEMORY_ZONE": z.Domain}})
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	b, stop, err := launch(ctx, z, key, binary)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	for kind, values := range map[string][]string{
		"A":     {"192.0.2.1", "192.0.2.2"},
		"AAAA":  {"2001:db8::1", "2001:db8::2"},
		"CNAME": {"a.example.org.", "b.example.org."},
		"TXT":   {`"abc"`, `"first" "second"`},
		"SRV":   {"1 1 443 a.example.org.", "1 2 443 b.example.org."},
	} {
		domain := "www.example.org"
		if kind == "SRV" {
			domain = "_sip._tcp.example.org"
		}
		empty := []evidence.Set{{Domain: domain, Type: kind, Targets: []string{}}, {Domain: evidence.MarkerName(domain, kind), Type: "TXT", Targets: []string{}}}
		before := empty
		for _, answer := range append(values, "") {
			inv, err := b.observe(ctx)
			if err != nil {
				t.Fatal("observe", err)
			}
			after := slices.Clone(empty)
			if answer != "" {
				after[0].Targets = []string{answer}
				after[1].Targets = []string{z.MarkerValue(domain, kind)}
			}
			if err := b.apply(ctx, inv.revision, before, after); err != nil {
				t.Fatal("apply", answer, err)
			}
			before = after
		}
		if inv, err := b.observe(ctx); err != nil || len(inv.rows) != 0 {
			t.Fatal("withdrawal", err)
		}
	}
}
