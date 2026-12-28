// Package cryptography protects bounded, purpose-bound values in process.
// Callers authenticate the source and authorize every use and publication.
package cryptography

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"sync"
	"unicode/utf8"

	"filippo.io/age"
)

const (
	MaxData   = 64 << 10
	MaxSealed = 256 << 10
	maxInner  = 128 << 10
)

var (
	ErrInvalid = errors.New("invalid or inaccessible protected material")
	ErrLocked  = errors.New("private operation unavailable")
)

// Binding is independently selected by the owner, never extracted from ciphertext.
type Binding struct {
	Purpose string            `json:"purpose"`
	Context map[string]string `json:"context"`
}

// NamedBinding binds a value to a name within a cryptographic scope.
func NamedBinding(scope, purpose, name string) Binding {
	return Binding{Purpose: purpose, Context: map[string]string{"scope": scope, "name": name}}
}

func validType(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for i := range len(s) {
		if s[i] < 33 || s[i] > 126 {
			return false
		}
	}
	return true
}

func (b Binding) valid() bool {
	if !validType(b.Purpose) || b.Context["scope"] == "" {
		return false
	}
	remaining := 16 << 10
	for k, v := range b.Context {
		remaining -= len(k) + len(v) + 6
		if remaining < 0 || k == "" || v == "" || !utf8.ValidString(k) || !utf8.ValidString(v) {
			return false
		}
	}
	data, err := json.Marshal(b.Context)
	return err == nil && len(data) <= 16<<10
}

func (b Binding) matches(other Binding) bool {
	return b.Purpose == other.Purpose && maps.Equal(b.Context, other.Context)
}

type payload struct {
	Version int `json:"version"`
	Binding
	Data []byte `json:"data"`
}

func recipient(pin string) (*age.HybridRecipient, error) {
	if len(pin) == 0 || len(pin) > 8192 {
		return nil, ErrInvalid
	}
	r, err := age.ParseHybridRecipient(pin)
	if err != nil || r.String() != pin {
		return nil, ErrInvalid
	}
	return r, nil
}

func ValidRecipient(pin string) bool {
	_, err := recipient(pin)
	return err == nil
}

// Recipients groups public pins with the scope selected by their owner.
type Recipients struct {
	Scope string
	Pins  []string
}

// SealNamed binds the value to the given purpose and name.
func (r Recipients) SealNamed(ctx context.Context, purpose, name string, data []byte) ([]byte, error) {
	return Seal(ctx, NamedBinding(r.Scope, purpose, name), data, r.Pins...)
}

// Seal uses exactly the canonical public pins approved by the caller.
func Seal(ctx context.Context, b Binding, data []byte, pins ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(pins) == 0 || len(pins) > 2 {
		return nil, ErrInvalid
	}
	var recipients []age.Recipient
	for i, pin := range pins {
		r, err := recipient(pin)
		if err != nil || slices.Contains(pins[:i], pin) {
			return nil, ErrInvalid
		}
		recipients = append(recipients, r)
	}
	return encrypt(ctx, b, data, recipients...)
}

type destination struct{ buf bytes.Buffer }

func (w *destination) Write(data []byte) (int, error) {
	if len(data) > MaxSealed-w.buf.Len() {
		return 0, ErrInvalid
	}
	return w.buf.Write(data)
}

func encrypt(ctx context.Context, b Binding, data []byte, recipients ...age.Recipient) ([]byte, error) {
	if !b.valid() || len(data) == 0 || len(data) > MaxData {
		return nil, ErrInvalid
	}
	raw, err := json.Marshal(payload{1, b, data})
	defer clear(raw)
	if err != nil || len(raw) > maxInner {
		return nil, ErrInvalid
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	var dst destination
	w, err := age.Encrypt(&dst, recipients...)
	if err != nil {
		return nil, ErrInvalid
	}
	n, err := w.Write(raw)
	if err != nil || n != len(raw) || w.Close() != nil {
		return nil, ErrInvalid
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return dst.buf.Bytes(), nil
}

func decrypt(ctx context.Context, id age.Identity, b Binding, sealed []byte) ([]byte, error) {
	if !b.valid() || len(sealed) == 0 || len(sealed) > MaxSealed {
		return nil, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r, err := age.Decrypt(bytes.NewReader(sealed), id)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, ErrInvalid
	}
	raw, err := io.ReadAll(io.LimitReader(r, maxInner+1))
	defer clear(raw)
	var p payload
	if err != nil || len(raw) > maxInner || !utf8.Valid(raw) || json.Unmarshal(raw, &p) != nil ||
		p.Version != 1 || !b.matches(p.Binding) || len(p.Data) == 0 || len(p.Data) > MaxData {
		clear(p.Data)
		return nil, ErrInvalid
	}
	canonical, err := json.Marshal(p)
	defer clear(canonical)
	if err != nil || !bytes.Equal(raw, canonical) {
		clear(p.Data)
		return nil, ErrInvalid
	}
	if err = ctx.Err(); err != nil {
		clear(p.Data)
		return nil, err
	}
	return p.Data, nil
}

// Carry the lock and the private material behind a pointer so copies close together.
type private struct{}

func (private) Format(f fmt.State, _ rune)   { io.WriteString(f, "[private]") }
func (private) MarshalText() ([]byte, error) { return nil, ErrLocked }
func (private) MarshalJSON() ([]byte, error) { return nil, ErrLocked }

type Opener struct {
	private
	scope string
	state *opening
}

type opening struct {
	sync.Mutex
	life    context.Context
	key     *age.HybridIdentity
	allowed []Binding
	pending bool
	session bool
}

func bounded(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, ok := ctx.Deadline(); !ok {
		return ErrLocked
	}
	return nil
}

// NewSession freezes all known fields. Bind completes the context after
// authenticated read-back of the newly assigned request identity.
func NewSession(life context.Context, known Binding) (Opener, string, error) {
	if err := bounded(life); err != nil {
		return Opener{}, "", err
	}
	if !known.valid() {
		return Opener{}, "", ErrInvalid
	}
	known.Context = maps.Clone(known.Context)
	key, err := age.GenerateHybridIdentity()
	if err != nil {
		return Opener{}, "", ErrInvalid
	}
	if err = life.Err(); err != nil {
		return Opener{}, "", err
	}
	s := &opening{life: life, key: key, allowed: []Binding{known}, pending: true, session: true}
	return Opener{scope: known.Context["scope"], state: s}, key.Recipient().String(), nil
}

func (o Opener) Bind(complete Binding) error {
	s := o.state
	if s == nil {
		return ErrLocked
	}
	s.Lock()
	defer s.Unlock()
	if s.key == nil || !s.pending || s.life.Err() != nil {
		return ErrLocked
	}
	known := s.allowed[0]
	if !complete.valid() || complete.Purpose != known.Purpose || len(complete.Context) <= len(known.Context) {
		return ErrInvalid
	}
	for k, v := range known.Context {
		if complete.Context[k] != v {
			return ErrInvalid
		}
	}
	complete.Context = maps.Clone(complete.Context)
	s.allowed[0] = complete
	s.pending = false
	return nil
}

// LoadOpener consumes a private encoding supplied by the independently trusted
// loader. The owner cancels life on reassignment or loss of trust.
func LoadOpener(life context.Context, scope, pin string, allowed []Binding, load func(context.Context) ([]byte, error)) (Opener, error) {
	if err := bounded(life); err != nil {
		return Opener{}, err
	}
	if load == nil || !ValidRecipient(pin) || len(allowed) == 0 {
		return Opener{}, ErrInvalid
	}
	s := &opening{life: life}
	for _, b := range allowed {
		if !b.valid() || b.Context["scope"] != scope {
			return Opener{}, ErrInvalid
		}
		b.Context = maps.Clone(b.Context)
		s.allowed = append(s.allowed, b)
	}
	secret, err := load(life)
	defer clear(secret)
	if life.Err() != nil {
		return Opener{}, life.Err()
	}
	if err != nil || len(secret) == 0 || len(secret) > MaxData {
		return Opener{}, ErrLocked
	}
	s.key, err = parseOpener(secret, pin)
	if err != nil {
		return Opener{}, err
	}
	if err = life.Err(); err != nil {
		return Opener{}, err
	}
	return Opener{scope: scope, state: s}, nil
}

func parseOpener(secret []byte, pin string) (*age.HybridIdentity, error) {
	key, err := age.ParseHybridIdentity(string(secret))
	if err != nil || key.String() != string(secret) || key.Recipient().String() != pin {
		return nil, ErrInvalid
	}
	return key, nil
}

// OpenNamed uses the scope fixed when this opener was created.
func (o Opener) OpenNamed(ctx context.Context, purpose, name string, sealed []byte) ([]byte, error) {
	return o.Open(ctx, NamedBinding(o.scope, purpose, name), sealed)
}

// Open releases only a complete authenticated value. A successful session
// opening consumes its identity. The caller owns and should clear the bytes.
func (o Opener) Open(ctx context.Context, b Binding, sealed []byte) ([]byte, error) {
	s := o.state
	if s == nil {
		return nil, ErrLocked
	}
	s.Lock()
	defer s.Unlock()
	if s.key == nil || s.pending || s.life.Err() != nil {
		return nil, ErrLocked
	}
	if !slices.ContainsFunc(s.allowed, b.matches) {
		return nil, ErrInvalid
	}
	data, err := decrypt(ctx, s.key, b, sealed)
	if s.life.Err() != nil {
		clear(data)
		return nil, s.life.Err()
	}
	if err == nil && s.session {
		s.key = nil
	}
	return data, err
}

func (o Opener) Close() {
	if s := o.state; s != nil {
		s.Lock()
		defer s.Unlock()
		s.key = nil
		s.allowed = nil
	}
}
