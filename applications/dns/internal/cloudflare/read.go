// Package cloudflare reads one zone for the standalone verification command.
// The DNS controller has neither an API token nor a provider client.
package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/theking90000/chomage/applications/dns/evidence"
)

const (
	maxRecords = 1000
	maxBody    = 8 << 20
	freshness  = 30 * time.Second
)

var (
	errRead    = errors.New("Cloudflare read failed or returned incomplete data")
	errZone    = errors.New("expected an active, unpaused full zone with the approved account, ID and domain")
	errStale   = errors.New("provider evidence expired or changed during observation")
	providerID = regexp.MustCompile("^[a-f0-9]{32}$")
	recordType = regexp.MustCompile("^[A-Z][A-Z0-9]*$")
)

type zoneDetail struct {
	ID, Name, Status, Type string
	Account                struct{ ID string }
	Paused                 *bool
}

type record struct {
	ID, Name, Type, Content string
	ZoneID                  string `json:"zone_id"`
	Proxied                 *bool
	PrivateRouting          bool      `json:"private_routing"`
	ModifiedOn              time.Time `json:"modified_on"`
}

type page struct {
	Page       int
	PerPage    int `json:"per_page"`
	Count      *int
	TotalCount *int `json:"total_count"`
	TotalPages *int `json:"total_pages"`
	Cursor     string
	PrevCursor string `json:"prev_cursor"`
}

type reader struct {
	client  *http.Client
	base    string
	token   []byte
	started time.Time
}

// get uses a fixed HTTPS origin. Never surface a provider error, URL,
// response body or transport diagnostic through the credential boundary.
func (r *reader) get(ctx context.Context, path string, out any) (page, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.base+path, nil)
	if err != nil {
		return page{}, errRead
	}
	req.Header.Set("Authorization", "Bearer "+string(r.token))
	req.Header.Set("Cache-Control", "no-cache")
	res, err := r.client.Do(req)
	if err != nil {
		return page{}, errRead
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return page{}, errRead
	}
	stamp, err := http.ParseTime(res.Header.Get("Date"))
	if age := res.Header.Get("Age"); err != nil || age != "" && age != "0" || stamp.Before(r.started.Add(-10*time.Second)) || stamp.After(r.started.Add(10*time.Second)) {
		return page{}, errStale
	}
	var body struct {
		Success bool
		Errors  []json.RawMessage
		Result  json.RawMessage
		Info    page `json:"result_info"`
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil || len(data) > maxBody || json.Unmarshal(data, &body) != nil || !body.Success || len(body.Errors) > 0 || json.Unmarshal(body.Result, out) != nil {
		return page{}, errRead
	}
	return body.Info, nil
}

func (r *reader) inventory(ctx context.Context, z evidence.Zone) ([]record, error) {
	var zone zoneDetail
	if _, err := r.get(ctx, "", &zone); err != nil {
		return nil, err
	}
	if zone.ID != z.ZoneID || zone.Account.ID != z.AccountID || zone.Name != z.Domain || zone.Type != "full" ||
		zone.Status != "active" || zone.Paused == nil || *zone.Paused {
		return nil, errZone
	}

	// Multiple offset pages can skip records during a concurrent change. The
	// first profile requires a single bounded page with explicit totals.
	var rows []record
	p, err := r.get(ctx, "/dns_records?page=1&per_page=1000", &rows)
	if err != nil {
		return nil, err
	}
	if rows == nil || p.Page != 1 || p.Cursor != "" || p.PrevCursor != "" || p.PerPage != maxRecords || len(rows) > maxRecords ||
		p.Count == nil || *p.Count != len(rows) || p.TotalCount == nil || *p.TotalCount != len(rows) ||
		p.TotalPages == nil || *p.TotalPages != 1 && !(len(rows) == 0 && *p.TotalPages == 0) {
		return nil, errRead
	}
	slices.SortFunc(rows, func(a, b record) int { return strings.Compare(a.ID, b.ID) })
	for i, row := range rows {
		if row.ID == "" || i > 0 && rows[i-1].ID == row.ID || row.ModifiedOn.IsZero() ||
			row.ZoneID != "" && row.ZoneID != z.ZoneID ||
			row.Name != z.Domain && !strings.HasSuffix(row.Name, "."+z.Domain) || row.Name != strings.ToLower(row.Name) ||
			!recordType.MatchString(row.Type) || row.Content == "" && (row.Type == "TXT" || row.Type == "A" || row.Type == "AAAA") {
			return nil, errRead
		}
	}
	return rows, nil
}

type Snapshot struct {
	zone    evidence.Zone
	rows    []record
	started time.Time
}

func (s Snapshot) Expires() time.Time { return s.started.Add(freshness) }

func Observe(ctx context.Context, z evidence.Zone, token []byte) (Snapshot, error) {
	return observe(ctx, z, token, nil, time.Now())
}

func observe(ctx context.Context, z evidence.Zone, token []byte, transport http.RoundTripper, started time.Time) (Snapshot, error) {
	if err := z.Validate(); err != nil {
		return Snapshot{}, err
	}
	if z.Provider != "cloudflare" || !providerID.MatchString(z.AccountID) || !providerID.MatchString(z.ZoneID) {
		return Snapshot{}, errZone
	}
	if len(token) == 0 || len(token) > 4096 {
		return Snapshot{}, errRead
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	r := reader{
		client: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		base:   "https://api.cloudflare.com/client/v4/zones/" + z.ZoneID,
		token:  token, started: started,
	}
	first, err := r.inventory(ctx, z)
	if err != nil {
		return Snapshot{}, err
	}
	second, err := r.inventory(ctx, z)
	if err != nil {
		return Snapshot{}, err
	}
	if ctx.Err() != nil || !reflect.DeepEqual(first, second) {
		return Snapshot{}, errStale
	}
	return Snapshot{zone: z, rows: second, started: started}, nil
}
