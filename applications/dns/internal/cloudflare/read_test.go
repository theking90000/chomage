package cloudflare

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/theking90000/chomage/applications/dns/evidence"
)

var (
	zone = evidence.Zone{Provider: "cloudflare", InstallationID: "e6d51aa7-9c2e-4441-8c43-495a53ce720b", AccountID: strings.Repeat("1", 32),
		ZoneID: strings.Repeat("2", 32), Domain: "example.org"}
	now = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
)

const (
	domain = "www.example.org"
	detail = `{"success":true,"result":{"name":"example.org","id":"22222222222222222222222222222222","account":{"id":"11111111111111111111111111111111"},"status":"active","type":"full","paused":false}}`
)

func pageFor(rows ...string) string {
	return fmt.Sprintf(`{"success":true,"result":[%s],"result_info":{"count":%d,"page":1,"per_page":1000,"total_count":%d,"total_pages":1}}`, strings.Join(rows, ","), len(rows), len(rows))
}

func row(id, name, kind, content string) string {
	return fmt.Sprintf(`{"id":%q,"name":%q,"type":%q,"content":%q,"proxied":false,"modified_on":"2025-12-01T10:00:00Z"}`, id, name, kind, content)
}

type transport func(req *http.Request) (*http.Response, error)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func replay(t *testing.T, replies ...string) (Snapshot, error) {
	t.Helper()
	token := rand.Text()
	calls := 0
	stub := transport(func(req *http.Request) (*http.Response, error) {
		path := "/client/v4/zones/" + zone.ZoneID
		if calls%2 == 1 {
			path += "/dns_records?page=1&per_page=1000"
		}
		if req.Method != "GET" || req.URL.String() != "https://api.cloudflare.com"+path || req.Header.Get("Authorization") != "Bearer "+token || calls >= len(replies) {
			t.Fatal("unexpected request")
		}
		body := replies[calls]
		calls++
		headers := http.Header{"Date": {now.Format(http.TimeFormat)}}
		status := http.StatusOK
		switch body {
		case "offline":
			return nil, errors.New(token)
		case "denied":
			status, body = http.StatusForbidden, token
		case "redirect":
			status = http.StatusFound
			headers.Set("Location", "https://api.cloudflare.com/other")
		case "cached":
			headers.Set("Age", "5")
			body = detail
		case "old":
			headers.Set("Date", now.Add(-time.Hour).Format(http.TimeFormat))
			body = detail
		}
		return &http.Response{StatusCode: status, Header: headers, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	got, err := observe(t.Context(), zone, []byte(token), stub, now)
	if err != nil && strings.Contains(err.Error(), token) {
		t.Fatal("exposed credential")
	}
	return got, err
}

func read(t *testing.T, rows ...string) Snapshot {
	t.Helper()
	body := pageFor(rows...)
	snapshot, err := replay(t, detail, body, detail, body)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func TestUnionDriftAndWithdrawal(t *testing.T) {
	a := row("1", domain, "A", "192.0.2.1")
	b := row("2", domain, "A", "192.0.2.2")
	marker := row("3", evidence.MarkerName(domain, "A"), "TXT", zone.MarkerValue(domain, "A"))
	full := read(t, b, marker, a)
	want := func(targets ...string) []evidence.Set {
		return []evidence.Set{{Domain: domain, Type: "A", Targets: targets}}
	}
	both := want("192.0.2.1", "192.0.2.2")
	if full.Verify(zone, want("192.0.2.1", "192.0.2.1", "192.0.2.2"), now) != nil || full.Verify(zone, both, now) != nil {
		t.Fatal("duplicate contribution changed the union")
	}
	remaining := want("192.0.2.2")
	if full.Verify(zone, remaining, now) == nil || read(t, b, marker).Verify(zone, remaining, now) != nil || read(t, b, marker).Verify(zone, both, now) == nil {
		t.Fatal("failed to distinguish old and remaining sets")
	}
	gone := want([]string{}...)
	if read(t).Verify(zone, gone, now) != nil || read(t, b).Verify(zone, gone, now) == nil ||
		read(t, marker).Verify(zone, gone, now) == nil || full.Verify(zone, gone, now) == nil {
		t.Fatal("withdrawal requires absence of both data and marker")
	}
	for name, rows := range map[string][]string{
		"foreign owner":         {a, b, strings.Replace(marker, zone.OwnerID(), "foreign", 1)},
		"foreign child":         {a, b, strings.Replace(marker, zone.ChildName(domain, "A"), "other", 1)},
		"missing marker":        {a, b},
		"surviving omitted set": {a, b, marker, row("4", evidence.MarkerName("other.example.org", "A"), "TXT", zone.MarkerValue("other.example.org", "A"))},
		"marker collision":      {a, b, marker, row("4", evidence.MarkerName(domain, "A"), "TXT", "other")},
		"duplicate data":        {a, b, marker, row("4", domain, "A", "192.0.2.1")},
		"incompatible alias":    {a, b, marker, row("4", domain, "CNAME", "alias.example.org")},
		"proxied":               {strings.Replace(a, "false", "true", 1), b, marker},
	} {
		if read(t, rows...).Verify(zone, both, now) == nil {
			t.Fatalf("accepted %s", name)
		}
	}
	if full.Verify(zone, both, full.Expires()) == nil || full.Verify(zone, both, now.Add(-time.Second)) == nil {
		t.Fatal("stale or future evidence accepted")
	}
	v6 := []evidence.Set{{Domain: zone.Domain, Type: "AAAA", Targets: []string{"2001:db8::1"}}}
	apex := read(t, row("1", zone.Domain, "AAAA", "2001:0db8::1"), row("2", evidence.MarkerName(zone.Domain, "AAAA"), "TXT", zone.MarkerValue(zone.Domain, "AAAA")))
	if err := apex.Verify(zone, v6, now); err != nil {
		t.Fatal(err)
	}
}

func TestUnknownIsNotAbsence(t *testing.T) {
	empty := pageFor()
	marker := row("3", evidence.MarkerName(domain, "A"), "TXT", zone.MarkerValue(domain, "A"))
	for reason, replies := range map[string][]string{
		"denied": {"denied"}, "redirect": {"redirect"}, "cached": {"cached"}, "old": {"old"},
		"read failed":       {detail, empty, detail, "offline"},
		"wrong account":     {strings.Replace(detail, zone.AccountID, zone.ZoneID, 1)},
		"wrong zone":        {strings.Replace(detail, zone.ZoneID, zone.AccountID, 1)},
		"wrong apex":        {strings.Replace(detail, zone.Domain, "other.example", 1)},
		"partial page":      {detail, strings.Replace(empty, `"total_count":0`, `"total_count":1`, 1)},
		"missing total":     {detail, strings.Replace(empty, "total_count", "other", 1)},
		"other zone row":    {detail, pageFor(strings.Replace(marker, `"id":`, `"zone_id":"other","id":`, 1))},
		"cursor":            {detail, strings.Replace(empty, `"count":`, `"prev_cursor":"previous","count":`, 1)},
		"duplicate ID":      {detail, pageFor(marker, marker)},
		"null":              {detail, strings.Replace(empty, "[]", "null", 1)},
		"owner race":        {detail, pageFor(marker), detail, pageFor(strings.Replace(marker, zone.OwnerID(), "other", 1))},
		"record reappeared": {detail, empty, detail, pageFor(marker)},
	} {
		if snapshot, err := replay(t, replies...); err == nil || snapshot.rows != nil {
			t.Fatalf("trusted %s", reason)
		}
	}
}

func TestExactRecordData(t *testing.T) {
	for _, set := range []evidence.Set{
		{Domain: domain, Type: "CNAME", Targets: []string{"other.example.org."}},
		{Domain: "_sip._tcp.example.org", Type: "SRV", Targets: []string{"1 2 5060 sip.example.org."}},
		{Domain: "_verify.example.org", Type: "TXT", Targets: []string{`"ab" "cd"`}},
	} {
		marker := row("1", evidence.MarkerName(set.Domain, set.Type), "TXT", zone.MarkerValue(set.Domain, set.Type))
		data := row("2", set.Domain, set.Type, strings.TrimSuffix(set.Targets[0], "."))
		if err := read(t, marker, data).Verify(zone, []evidence.Set{set}, now); err != nil {
			t.Fatal(set.Type, err)
		}
		if set.Type == "TXT" && read(t, marker, row("2", set.Domain, "TXT", `"abcd"`)).Verify(zone, []evidence.Set{set}, now) == nil {
			t.Fatal("lost segment boundaries")
		}
	}
}
