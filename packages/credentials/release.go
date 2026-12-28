package credentials

import (
	"context"
	"crypto/sha256"
	"time"

	"github.com/theking90000/chomage/base"
	crypto "github.com/theking90000/chomage/packages/cryptography"
)

// Release contains the credential facts verified by the protected owner.
// The owner must refuse the observation if either holder lacks access.
// Keep the four observations separate so a disagreement prevents disclosure.
type Release struct {
	Version
	Principal, Session, Releaser, Handle string
	Time                                 TimeWindow
	Until                                time.Time

	Selected  struct{ Account, Credential string }
	Committed struct {
		Account, Credential, Custody string
		Digest                       [sha256.Size]byte
	}
	Assigned struct{ By, Account, ID, Session string }
	Provider struct {
		Account, Credential, Assignment string
		Digest                          [sha256.Size]byte
	}
}

func (r Release) check(sealed []byte) error {
	if !r.valid() || !validID(r.Principal) || !validID(r.Session) ||
		!validID(r.Releaser) || !validID(r.Handle) || !validID(r.Assigned.By) ||
		r.Assigned.By == r.Principal || r.Assigned.Session != r.Session {
		return errInvalid
	}
	if err := r.Time.before(r.Until); err != nil {
		return err
	}
	account, credential := r.Selected.Account, r.Selected.Credential
	if account == "" || credential == "" || r.Assigned.ID == "" ||
		r.Committed.Account != account || r.Assigned.Account != account || r.Provider.Account != account ||
		r.Committed.Credential != credential || r.Provider.Credential != credential ||
		r.Committed.Custody != r.Custody || r.Assigned.ID != r.Provider.Assignment ||
		r.Committed.Digest != sha256.Sum256(sealed) || r.Provider.Digest != r.Committed.Digest {
		return errInvalid
	}
	return nil
}

// Local requires a fresh, verified release before opening and again at handoff.
func Local(ctx context.Context, o crypto.Opener, observe func(context.Context) (Release, Key, error), use func([]byte) error) (base.Result, error) {
	if observe == nil || use == nil {
		return base.Result{}, errInvalid
	}
	r, k, err := observe(ctx)
	if err != nil {
		return failure(ctx, err)
	}
	raw, err := k.message(r.Version)
	if err != nil {
		return base.Result{}, err
	}
	if err := r.check(raw); err != nil {
		return failure(ctx, err)
	}
	material, err := o.Open(ctx, r.Binding(), raw)
	if err == crypto.ErrLocked {
		return base.Result{State: base.Blocked, Message: "unlock the assigned opener"}, nil
	}
	if err != nil {
		return base.Result{}, err
	}
	defer clear(material)
	fresh, current, err := observe(ctx)
	if err != nil {
		return failure(ctx, err)
	}
	if current != k || !r.same(fresh) {
		return base.Result{Message: "release assignment changed"}, nil
	}
	if err := fresh.check(raw); err != nil {
		return failure(ctx, err)
	}
	if err = ctx.Err(); err != nil {
		return base.Result{}, err
	}
	if use(material) != nil {
		return base.Result{}, errUse
	}
	return base.Result{State: base.Converged}, ctx.Err()
}

// The observation time advances between checks. A replacement assignment
// cannot inherit an open request.
func (r Release) same(other Release) bool {
	r.Time, other.Time = TimeWindow{}, TimeWindow{}
	return r == other
}
