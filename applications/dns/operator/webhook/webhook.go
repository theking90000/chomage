// Package webhook uses the pinned ExternalDNS executable as the provider.
package webhook

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/theking90000/chomage/applications/dns/operator/evidence"
)

const media = "application/external.dns.webhook+json;version=1"

var errWebhook = errors.New("unverified ExternalDNS webhook response or binding")
var client = &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

type binding struct {
	zone evidence.Zone
	url  string
}

func (b binding) request(ctx context.Context, path string, body, out any) error {
	method := http.MethodGet
	var input io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return errWebhook
		}
		input = bytes.NewReader(raw)
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, b.url+path, input)
	if err != nil {
		return errWebhook
	}

	req.Header.Set("Accept", media)
	req.Header.Set("Cache-Control", "no-cache")
	if body != nil {
		req.Header.Set("Content-Type", media)
	}
	resp, err := client.Do(req)
	if err != nil {
		return errWebhook
	}
	defer resp.Body.Close()
	if out == nil && resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if out == nil || resp.StatusCode != http.StatusOK || path == "/" && resp.Header.Get("Content-Type") != media {
		return errWebhook
	}
	const limit = 8 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(raw) > limit || json.Unmarshal(raw, out) != nil {
		return errWebhook
	}
	return nil
}

type endpoint struct {
	evidence.Set
	TTL        int64             `json:"recordTTL,omitempty"`
	Identifier string            `json:"setIdentifier,omitempty"`
	Specific   []json.RawMessage `json:"providerSpecific,omitempty"`
	Labels     map[string]string `json:"labels,omitempty"`
}

func normalize(e *endpoint, domain string) error {
	e.Domain = strings.ToLower(strings.TrimSuffix(e.Domain, "."))
	if e.Domain != domain && !strings.HasSuffix(e.Domain, "."+domain) || len(e.Targets) == 0 || e.Type == "" || strings.ToUpper(e.Type) != e.Type || e.Identifier != "" {
		return errWebhook
	}
	switch e.Type {
	case "A", "AAAA", "CNAME", "TXT", "SRV":
		for i, s := range e.Targets {
			if (e.Type == "CNAME" || e.Type == "SRV") && !strings.HasSuffix(s, ".") {
				e.Targets[i] += "."
			}
			if e.Type == "TXT" && !strings.HasPrefix(s, "\"") {
				return errWebhook
			}
		}
		targets, err := evidence.CanonicalTargets(e.Type, e.Targets)
		if err != nil || len(targets) != len(e.Targets) {
			return errWebhook
		}
		e.Targets = targets
	default:
		slices.Sort(e.Targets)
	}
	return nil
}

type inventory struct {
	zone     evidence.Zone
	rows     []endpoint
	revision string
}

func (b binding) observe(ctx context.Context) (inventory, error) {
	z := b.zone
	var rows []endpoint
	if b.request(ctx, "/records", nil, &rows) != nil || rows == nil {
		return inventory{}, errWebhook
	}
	for i := range rows {
		if normalize(&rows[i], z.Domain) != nil {
			return inventory{}, errWebhook
		}
	}
	slices.SortFunc(rows, func(a, b endpoint) int {
		if a.Domain != b.Domain {
			return strings.Compare(a.Domain, b.Domain)
		}
		return strings.Compare(a.Type, b.Type)
	})
	for i := 1; i < len(rows); i++ {
		if rows[i-1].Domain == rows[i].Domain && rows[i-1].Type == rows[i].Type {
			return inventory{}, errWebhook
		}
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		return inventory{}, errWebhook
	}
	sum := sha256.Sum256(raw)
	return inventory{z, rows, hex.EncodeToString(sum[:])}, nil
}

func Read(ctx context.Context, want evidence.Zone, credential []byte) (evidence.Zone, []evidence.Set, string, error) {
	b, stop, err := launch(ctx, want, credential, "/external-dns")
	if err != nil {
		return evidence.Zone{}, nil, "", err
	}
	defer stop()
	inv, err := b.observe(ctx)
	if err != nil {
		return evidence.Zone{}, nil, "", err
	}
	sets := make([]evidence.Set, len(inv.rows))
	for i, r := range inv.rows {
		sets[i] = r.Set
	}
	return inv.zone, sets, inv.revision, nil
}

type changes struct {
	Create    []endpoint `json:"create,omitempty"`
	Delete    []endpoint `json:"delete,omitempty"`
	UpdateOld []endpoint `json:"updateOld,omitempty"`
	UpdateNew []endpoint `json:"updateNew,omitempty"`
}

// Apply rechecks the full inventory before a single POST. The webhook
// protocol lacks compare-and-swap and requires exclusive writer access.
func Apply(ctx context.Context, zone evidence.Zone, credential []byte, revision string, before, after []evidence.Set) error {
	if len(before) != 2 || len(after) != 2 {
		return errWebhook
	}
	b, stop, err := launch(ctx, zone, credential, "/external-dns")
	if err != nil {
		return err
	}
	defer stop()
	return b.apply(ctx, revision, before, after)
}

func (b binding) apply(ctx context.Context, revision string, before, after []evidence.Set) error {
	zone := b.zone
	inv, err := b.observe(ctx)
	if err != nil || inv.zone != zone || revision != inv.revision {
		return errWebhook
	}
	var delta changes
	for i, old := range before {
		next := after[i]
		if old.Domain != next.Domain || old.Type != next.Type || old.Targets == nil || next.Targets == nil {
			return errWebhook
		}
		var current endpoint
		for _, row := range inv.rows {
			if row.Domain == old.Domain && row.Type == old.Type {
				current = row
				break
			}
		}
		if !slices.Equal(current.Targets, old.Targets) {
			return errWebhook
		}
		if slices.Equal(current.Targets, next.Targets) {
			continue
		}
		if len(next.Targets) == 0 {
			delta.Delete = append(delta.Delete, current)
			continue
		}
		var adjusted []endpoint
		if b.request(ctx, "/adjustendpoints", []endpoint{{Set: next}}, &adjusted) != nil || len(adjusted) != 1 {
			return errWebhook
		}
		check := adjusted[0]
		check.Targets = slices.Clone(check.Targets)
		if normalize(&check, zone.Domain) != nil || check.Domain != next.Domain || check.Type != next.Type || !slices.Equal(check.Targets, next.Targets) {
			return errWebhook
		}
		if len(current.Targets) == 0 {
			delta.Create = append(delta.Create, adjusted[0])
		} else {
			delta.UpdateOld = append(delta.UpdateOld, current)
			delta.UpdateNew = append(delta.UpdateNew, adjusted[0])
		}
	}
	if len(delta.Create)+len(delta.Delete)+len(delta.UpdateNew) == 0 {
		return nil
	}
	// Endpoint adjustment is a separate remote call. Recheck ownership
	// and data in case they changed during that round trip.
	if len(delta.Create)+len(delta.UpdateNew) > 0 {
		fresh, err := b.observe(ctx)
		if err != nil || fresh.zone != zone || fresh.revision != revision {
			return errWebhook
		}
	}
	return b.request(ctx, "/records", delta, nil)
}
