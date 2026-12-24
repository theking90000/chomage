package authorization

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/theking90000/chomage/packages/cryptography"
)

const (
	PolicyType       = "application/vnd.chomage.approval-set.v1+json"
	ConfirmationType = "application/vnd.chomage.confirmation.v1+json"
	maxRevision      = 1<<53 - 1
)

var (
	ErrEvidence = errors.New("missing or invalid protected evidence")
	ErrConflict = errors.New("protected record differs from expected issuance")
	ErrClaim    = errors.New("confirmation not acknowledged, do not dispatch")
)

// Source is selected independently per purpose. Configure exactly one value.
// A direct publisher is authenticated by the protected transport.
type Source struct {
	Publisher  string
	SigningPin string
}

// Document.Publisher is verified provenance, never a field from the wire.
type Document struct {
	Publisher string
	Bytes     []byte
}

func (s Source) decode(ctx context.Context, d Document, typ string, dst any) (string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	issuer, body := s.Publisher, d.Bytes
	switch {
	case s.SigningPin != "" && s.Publisher == "":
		var err error
		body, err = cryptography.Verify(ctx, s.SigningPin, typ, d.Bytes)
		if err != nil {
			return "", "", err
		}
		issuer, err = cryptography.KeyID(s.SigningPin)
		if err != nil {
			return "", "", err
		}
	case s.SigningPin == "" && Identifier(s.Publisher) && d.Publisher == s.Publisher:
	default:
		return "", "", ErrEvidence
	}
	if len(body) > cryptography.MaxBody || !utf8.Valid(body) || json.Unmarshal(body, dst) != nil {
		return "", "", ErrEvidence
	}
	canonical, err := json.Marshal(dst)
	if err != nil || !bytes.Equal(body, canonical) {
		return "", "", ErrEvidence
	}
	return issuer, digest(body), nil
}

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

type ApprovalSet struct {
	Scope    string `json:"scope"`
	Issuer   string `json:"issuer"`
	Revision int64  `json:"revision"`
	Grants   []Root `json:"grants"`
}

// Policy is the authenticated, immutable body. Verification alone does not
// prove currency. The owner supplies a current protected head to each pass.
type Policy struct {
	set  ApprovalSet
	head string
}

func (p *Policy) Head() string { return p.head }

// Root returns an independent copy so a projection owner can check whether
// the external system can enforce the restrictions on a witnessed path.
func (p *Policy) Root(id string) (Grant, bool) {
	for _, root := range p.set.Grants {
		if root.ID == id {
			g := root.Grant
			g.Require = slices.Clone(g.Require)
			if g.Capability != nil {
				g.Capability = &Capability{g.Capability.Action, maps.Clone(g.Capability.Target)}
			}
			return g, true
		}
	}
	return Grant{}, false
}

func (s Source) VerifyPolicy(ctx context.Context, scope string, d Document) (*Policy, error) {
	var set ApprovalSet
	issuer, head, err := s.decode(ctx, d, PolicyType, &set)
	if err != nil {
		return nil, err
	}
	if !Identifier(scope) || set.Scope != scope || set.Issuer != issuer || set.Revision < 1 || set.Revision > maxRevision || set.Grants == nil || len(set.Grants) > 256 {
		return nil, ErrEvidence
	}
	seen := map[string]bool{}
	for _, g := range set.Grants {
		if !Identifier(g.ID) || strings.HasPrefix(g.ID, "child:") || seen[g.ID] || !g.Grant.valid(true) {
			return nil, ErrEvidence
		}
		seen[g.ID] = true
	}
	return &Policy{set, head}, nil
}

// Review is reconstructed by the effect owner from the actual protected
// session and complete versioned plan, including the observed preconditions.
type Review struct {
	Executor, Session string
	Capability        Capability
	Plan              []byte
}
type Confirmation struct {
	Head       string     `json:"head"`
	ID         string     `json:"id"`
	Executor   string     `json:"executor"`
	Session    string     `json:"session"`
	Capability Capability `json:"capability"`
	Change     string     `json:"change"`
	IssuedAt   string     `json:"issuedAt"`
	ExpiresAt  string     `json:"expiresAt"`
}

func (r Review) Confirmation(p *Policy, start, end time.Time) (Confirmation, error) {
	if p == nil || p.head == "" || len(r.Plan) == 0 || !Identifier(r.Executor) || !Identifier(r.Session) || !r.Capability.Valid() ||
		!start.Before(end) || end.Sub(start) > 10*time.Minute || start.Nanosecond() != 0 || end.Nanosecond() != 0 {
		return Confirmation{}, ErrEvidence
	}
	var id [16]byte
	rand.Read(id[:])
	return Confirmation{
		Head: p.head, ID: hex.EncodeToString(id[:]), Executor: r.Executor, Session: r.Session,
		Capability: Capability{r.Capability.Action, maps.Clone(r.Capability.Target)},
		Change:     digest(r.Plan), IssuedAt: start.UTC().Format(time.RFC3339), ExpiresAt: end.UTC().Format(time.RFC3339),
	}, nil
}

func validID(s string) bool {
	if len(s) != 32 {
		return false
	}
	raw, err := hex.DecodeString(s)
	return err == nil && hex.EncodeToString(raw) == s
}

// VerifyConfirmation is also used after a successful claim. It never consumes it.
func (s Source) VerifyConfirmation(ctx context.Context, p *Policy, d Document, r Review, w Window) (string, error) {
	var c Confirmation
	if _, _, err := s.decode(ctx, d, ConfirmationType, &c); err != nil {
		return "", err
	}
	start, ok := instant(c.IssuedAt)
	end, valid := instant(c.ExpiresAt)
	if p == nil || p.head == "" || c.Head != p.head || !validID(c.ID) || !Identifier(c.Executor) || c.Executor != r.Executor ||
		!Identifier(c.Session) || c.Session != r.Session || !c.Capability.Valid() || !c.Capability.Equal(r.Capability) ||
		len(r.Plan) == 0 || c.Change != digest(r.Plan) || !ok || !valid || w.Before(end) != Allowed ||
		w.Earliest.Before(start) || end.Sub(start) > 10*time.Minute {
		return "", ErrEvidence
	}
	return c.ID, nil
}

type policySpec struct {
	Document string `json:"document"`
	Revision int64  `json:"revision"`
}
type ledger struct {
	Revision int64    `json:"revision"`
	Claimed  []string `json:"claimed"`
}

func (l *ledger) valid(rev int64) bool {
	if l == nil {
		return true
	}
	if l.Revision < 1 || l.Revision > rev || len(l.Claimed) < 1 || len(l.Claimed) > 4096 {
		return false
	}
	for i, id := range l.Claimed {
		if !validID(id) || i > 0 && l.Claimed[i-1] >= id {
			return false
		}
	}
	return true
}

func (l *ledger) insert(rev int64, id string) (*ledger, error) {
	if !validID(id) || !l.valid(rev) {
		return nil, ErrClaim
	}
	if l == nil || l.Revision < rev {
		return &ledger{rev, []string{id}}, nil
	}
	i, spent := slices.BinarySearch(l.Claimed, id)
	if spent || len(l.Claimed) >= 4096 {
		return nil, ErrClaim
	}
	return &ledger{rev, slices.Insert(slices.Clone(l.Claimed), i, id)}, nil
}

func (s policySpec) decode() (Document, error) {
	if len(s.Document) == 0 || len(s.Document) > 524288 {
		return Document{}, ErrEvidence
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(s.Document)
	if err != nil || base64.StdEncoding.EncodeToString(raw) != s.Document {
		return Document{}, ErrEvidence
	}
	return Document{Bytes: raw}, nil
}

// reserved is the independently protected history of all root IDs in scope.
// A removed ID cannot reappear, even after recovery.
func (p *Policy) successor(next *Policy, reserved map[string]bool) bool {
	if reserved == nil || p.set.Revision+1 != next.set.Revision || p.set.Scope != next.set.Scope || p.set.Issuer != next.set.Issuer {
		return false
	}
	old := map[string]Grant{}
	for _, r := range p.set.Grants {
		old[r.ID] = r.Grant
	}
	for _, r := range next.set.Grants {
		if prev, ok := old[r.ID]; ok {
			if !reflect.DeepEqual(prev, r.Grant) {
				return false
			}
		} else if reserved[r.ID] {
			return false
		}
	}
	return true
}
