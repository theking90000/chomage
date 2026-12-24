package cryptography

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"

	"filippo.io/age"
)

type Role string

const (
	Recovery Role = "recovery-opener/v1"
	Approval Role = "approval-signer/v1"
)

// Identity must be selected independently of the encrypted password record.
type Identity struct {
	Role  Role
	Scope string
	Pin   string
}

func (id Identity) binding() Binding {
	return Binding{string(id.Role), map[string]string{"scope": id.Scope, "pin": id.Pin}}
}

// Provision is an explicit, locally authorized creation. The trusted local client
// must obtain a strong, unique recovery password and retain the independent pin.
func Provision(ctx context.Context, role Role, scope, password string) (Identity, []byte, error) {
	if err := ctx.Err(); err != nil {
		return Identity{}, nil, err
	}
	if scope == "" || password == "" {
		return Identity{}, nil, ErrInvalid
	}
	id := Identity{Role: role, Scope: scope}
	var secret []byte
	switch role {
	case Recovery:
		key, err := age.GenerateHybridIdentity()
		if err != nil {
			return Identity{}, nil, ErrInvalid
		}
		id.Pin = key.Recipient().String()
		secret = []byte(key.String())
	case Approval:
		public, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return Identity{}, nil, ErrInvalid
		}
		id.Pin = base64.StdEncoding.EncodeToString(public)
		secret = key.Seed()
		clear(key)
	default:
		return Identity{}, nil, ErrInvalid
	}
	defer clear(secret)
	record, err := wrap(ctx, id, secret, password)
	if err != nil {
		return Identity{}, nil, err
	}
	return id, record, nil
}

// Limit simultaneous scrypt working sets. Cancellation while queued skips the KDF.
var passwordSlot = make(chan struct{}, 1)

func acquire(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case passwordSlot <- struct{}{}:
		return nil
	}
}

func wrap(ctx context.Context, id Identity, secret []byte, password string) ([]byte, error) {
	r, err := age.NewScryptRecipient(password)
	if err != nil {
		return nil, ErrInvalid
	}
	r.SetWorkFactor(18)
	if err = acquire(ctx); err != nil {
		return nil, err
	}
	record, err := encrypt(ctx, id.binding(), secret, r)
	<-passwordSlot
	if err != nil {
		return nil, err
	}
	check, err := unlock(ctx, id, record, password)
	defer clear(check)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(check, secret) {
		return nil, ErrInvalid
	}
	return record, nil
}

func unlock(ctx context.Context, id Identity, record []byte, password string) ([]byte, error) {
	if password == "" || (id.Role != Approval && id.Role != Recovery) {
		return nil, ErrInvalid
	}
	p, err := age.NewScryptIdentity(password)
	if err != nil {
		return nil, ErrInvalid
	}
	p.SetMaxWorkFactor(18)
	if err = acquire(ctx); err != nil {
		return nil, err
	}
	secret, err := decrypt(ctx, p, id.binding(), record)
	<-passwordSlot
	if err != nil {
		return nil, err
	}
	if id.Role == Recovery {
		_, err = parseOpener(secret, id.Pin)
	} else if len(secret) != ed25519.SeedSize {
		err = ErrInvalid
	} else {
		key := ed25519.NewKeyFromSeed(secret)
		if base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)) != id.Pin {
			err = ErrInvalid
		}
		clear(key)
	}
	if err != nil {
		clear(secret)
		return nil, ErrInvalid
	}
	if err = ctx.Err(); err != nil {
		clear(secret)
		return nil, err
	}
	return secret, nil
}

// Rewrap verifies both records without exposing the private encoding.
func Rewrap(ctx context.Context, id Identity, record []byte, oldPassword, newPassword string) ([]byte, error) {
	if newPassword == "" {
		return nil, ErrInvalid
	}
	secret, err := unlock(ctx, id, record, oldPassword)
	if err != nil {
		return nil, err
	}
	defer clear(secret)
	return wrap(ctx, id, secret, newPassword)
}

func WithOpener(ctx context.Context, id Identity, record []byte, password string, allowed []Binding, use func(Opener) error) error {
	if id.Role != Recovery || use == nil {
		return ErrInvalid
	}
	o, err := LoadOpener(ctx, id.Scope, id.Pin, allowed, func(ctx context.Context) ([]byte, error) {
		return unlock(ctx, id, record, password)
	})
	if err != nil {
		return err
	}
	defer o.Close()
	if err = use(o); err != nil {
		return err
	}
	return ctx.Err()
}
