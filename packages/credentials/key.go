// Package credentials manages sealed versions and delivery to an authenticated
// session. Provider operations and the choice of active version stay with the owner.
package credentials

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/theking90000/chomage/base"
	auth "github.com/theking90000/chomage/packages/authorization"
	crypto "github.com/theking90000/chomage/packages/cryptography"
)

const (
	apiVersion      = "credentials.chomage.dev/v1"
	keyPurpose      = "credential-key/v1"
	deliveryPurpose = "credential-delivery/v1"
)

var (
	ownerPattern = regexp.MustCompile("^[a-z0-9][a-z0-9._/-]{0,255}$")
	errInvalid   = errors.New("invalid or unverified credential record")
	errAccess    = errors.New("credential resource operation failed")
	errUse       = errors.New("local credential use failed")
)

// Version is the independently verified immutable ownership and custody binding.
type Version struct {
	Scope, Owner, Name, Custody string
}

func (v Version) valid() bool {
	return auth.Identifier(v.Scope) && auth.Identifier(v.Custody) && ownerPattern.MatchString(v.Owner) && len(validation.IsDNS1123Subdomain(v.Name)) == 0
}

func (v Version) Binding() crypto.Binding {
	return crypto.Binding{Purpose: keyPurpose, Context: map[string]string{"scope": v.Scope, "owner": v.Owner, "key": v.Name, "custody": v.Custody}}
}

func (v Version) Receive() auth.Capability {
	return auth.Capability{Action: apiVersion + "/receive", Target: map[string]string{"scope": v.Scope, "owner": v.Owner, "key": v.Name}}
}
func (v Version) Provision() auth.Capability {
	return auth.Capability{Action: apiVersion + "/provision", Target: v.Binding().Context}
}
func (v Version) Open(handle string) auth.Capability {
	return auth.Capability{Action: "cryptography.chomage.dev/v1/open", Target: map[string]string{
		"scope": v.Scope, "handle": handle, "purpose": keyPurpose, "record": v.Name,
	}}
}

// Key is the complete immutable spec. The version name is metadata.name.
type Key struct {
	Owner  string `json:"owner"`
	Sealed string `json:"sealed"`
}

func (Key) Format(f fmt.State, _ rune) { fmt.Fprint(f, "[sealed credential]") }

func decode(value string) ([]byte, error) {
	if len(value) == 0 || len(value) > base64.StdEncoding.EncodedLen(crypto.MaxSealed) {
		return nil, errInvalid
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(value)
	if err != nil || len(raw) > crypto.MaxSealed || base64.StdEncoding.EncodeToString(raw) != value || !bytes.HasPrefix(raw, []byte("age-encryption.org/v1\n")) {
		return nil, errInvalid
	}
	return raw, nil
}

func (k Key) message(v Version) ([]byte, error) {
	if !v.valid() || k.Owner != v.Owner {
		return nil, errInvalid
	}
	return decode(k.Sealed)
}

// Recover runs only under independent local recovery authority, on an
// authenticated checkout. A nil callback checks offline recovery without export.
func Recover(ctx context.Context, v Version, k Key, o crypto.Opener, use func([]byte) error) error {
	raw, err := k.message(v)
	if err != nil {
		return err
	}
	data, err := o.Open(ctx, v.Binding(), raw)
	if err != nil {
		return err
	}
	defer clear(data)
	if err = ctx.Err(); err != nil {
		return err
	}
	if use != nil && use(data) != nil {
		return errUse
	}
	return ctx.Err()
}

// Reservation is returned by the protected recovery store. Only a verified
// open attempt can publish. Missing history never establishes a first issuance.
type Reservation struct {
	Version
	Attempt, Revision, Producer, Recovery, Online string
	Committed                                     *Key
	Abandoned                                     bool
}

// Publication performs a conditional edit of an existing durable reservation.
// The domain owns reservation, abandonment and provider issuance. Publish must
// atomically exclude abandonment and all competing publications at that revision.
type Publication interface {
	Read(context.Context, Version) (Reservation, error)
	Publish(context.Context, Reservation, Key) error
}

// Enrollment is used by the trusted importer, outside normal delivery.
// Authorize checks the material's provider scope for all effective holders.
// Import returns a disposable local copy and never issues a new provider key.
type Enrollment struct {
	Expected  Reservation
	Store     Publication
	Authorize func(context.Context, Reservation) (auth.Evidence, error)
	Import    func(context.Context) ([]byte, error)
}

func (p Enrollment) check(ctx context.Context, r Reservation) (base.Result, error) {
	e, err := p.Authorize(ctx, r)
	if err != nil {
		return base.Result{}, errAccess
	}
	if e.Scope != r.Scope || e.Intent == nil || e.Intent.Session == "" {
		return base.Result{Message: "need authenticated importer"}, nil
	}
	return outcome(auth.Check(r.Producer, r.Provision(), e).Verdict), nil
}

func (p Enrollment) Reconcile(ctx context.Context) (base.Result, error) {
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	want := p.Expected
	if !want.valid() || !auth.Identifier(want.Attempt) || !auth.Identifier(want.Revision) || !auth.Identifier(want.Producer) ||
		!crypto.ValidRecipient(want.Recovery) || want.Committed != nil || want.Abandoned || p.Store == nil ||
		(want.Online != "" && (!crypto.ValidRecipient(want.Online) || want.Online == want.Recovery)) {
		return base.Result{State: base.Blocked, Message: "invalid issuance reservation"}, nil
	}
	r, err := p.Store.Read(ctx, want.Version)
	if err != nil {
		return base.Result{}, errAccess
	}
	if !auth.Identifier(r.Revision) {
		return base.Result{Message: "need verified reservation history"}, nil
	}
	if r.Version != want.Version || r.Attempt != want.Attempt || r.Producer != want.Producer || r.Recovery != want.Recovery || r.Online != want.Online || r.Abandoned {
		return base.Result{State: base.Blocked, Message: "reservation no longer applies"}, nil
	}
	if r.Committed != nil {
		if r.Revision == want.Revision {
			return base.Result{Message: "verify publication revision"}, nil
		}
		if _, err = r.Committed.message(want.Version); err != nil {
			return base.Result{}, err
		}
		return base.Result{State: base.Converged}, nil
	}
	if r != want || p.Authorize == nil || p.Import == nil {
		return base.Result{State: base.Blocked, Message: "need current approved import"}, nil
	}
	if result, err := p.check(ctx, r); err != nil || result.State != base.Converged {
		return result, err
	}
	if err = ctx.Err(); err != nil {
		return base.Result{}, err
	}
	material, err := p.Import(ctx)
	if err != nil {
		clear(material)
		return base.Result{}, errUse
	}
	pins := []string{r.Recovery}
	if r.Online != "" {
		pins = append(pins, r.Online)
	}
	raw, err := crypto.Seal(ctx, r.Binding(), material, pins...)
	clear(material)
	if err != nil {
		return base.Result{}, err
	}
	candidate := Key{r.Owner, base64.StdEncoding.EncodeToString(raw)}
	current, err := p.Store.Read(ctx, want.Version)
	if err != nil {
		return base.Result{}, errAccess
	}
	if current != want {
		return base.Result{State: base.Blocked, Message: "issuance reservation changed"}, nil
	}
	if result, err := p.check(ctx, current); err != nil || result.State != base.Converged {
		return result, err
	}
	if err = ctx.Err(); err != nil {
		return base.Result{}, err
	}
	// Only the authoritative read-back resolves a conflict or lost response.
	_ = p.Store.Publish(ctx, current, candidate)
	winner, err := p.Store.Read(ctx, want.Version)
	if ctx.Err() != nil {
		return base.Result{}, ctx.Err()
	}
	if err != nil {
		return base.Result{Message: "verify durable publication before retrying"}, nil
	}
	if winner.Abandoned {
		return base.Result{State: base.Blocked, Message: "issuance abandoned"}, nil
	}
	if winner.Committed == nil {
		return base.Result{Message: "durable publication unconfirmed"}, nil
	}
	stored := *winner.Committed
	winner.Committed = nil
	revision := winner.Revision
	winner.Revision = want.Revision
	if stored != candidate || winner != want || !auth.Identifier(revision) || revision == want.Revision {
		return base.Result{State: base.Blocked, Message: "conflicting durable publication"}, nil
	}
	return base.Result{State: base.Pending}, nil
}

func outcome(v auth.Verdict) base.Result {
	switch v {
	case auth.Allowed:
		return base.Result{State: base.Converged}
	case auth.Blocked:
		return base.Result{State: base.Blocked, Message: "credential operation denied"}
	default:
		return base.Result{Message: "need current credential evidence"}
	}
}
