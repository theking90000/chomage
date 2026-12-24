package cryptography

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"sync"
	"unicode/utf8"

	"github.com/secure-systems-lab/go-securesystemslib/dsse"
	strict "sigs.k8s.io/json"
)

const (
	MaxBody     = 256 << 10
	MaxEnvelope = 384 << 10
)

// The adapter is private. DSSE supplies the pre-authentication encoding.
type verifier ed25519.PublicKey

func (v verifier) Public() crypto.PublicKey { return ed25519.PublicKey(v) }
func (v verifier) KeyID() (string, error)   { return dsse.SHA256KeyID(v.Public()) }
func (v verifier) Verify(ctx context.Context, msg, sig []byte) error {
	if len(v) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize || !ed25519.Verify(ed25519.PublicKey(v), msg, sig) {
		return ErrInvalid
	}
	return ctx.Err()
}

type signingKey ed25519.PrivateKey

func (k signingKey) KeyID() (string, error) { return dsse.SHA256KeyID(ed25519.PrivateKey(k).Public()) }
func (k signingKey) Sign(ctx context.Context, msg []byte) ([]byte, error) {
	if len(k) != ed25519.PrivateKeySize {
		return nil, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return ed25519.Sign(ed25519.PrivateKey(k), msg), nil
}

type Signer struct {
	private
	state *signing
}

type signing struct {
	sync.Mutex
	life context.Context
	key  signingKey
	typ  string
	body []byte
}

// WithSigner permits at most one signature over the caller's approved bytes.
func WithSigner(ctx context.Context, id Identity, record []byte, password, typ string, body []byte, use func(Signer) error) error {
	if err := bounded(ctx); err != nil {
		return err
	}
	if id.Role != Approval || !validType(typ) || len(body) == 0 || len(body) > MaxBody || use == nil {
		return ErrInvalid
	}
	frozen := bytes.Clone(body)
	defer clear(frozen)
	seed, err := unlock(ctx, id, record, password)
	if err != nil {
		return err
	}
	s := Signer{state: &signing{life: ctx, key: signingKey(ed25519.NewKeyFromSeed(seed)), typ: typ, body: frozen}}
	clear(seed)
	defer s.Close()
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = use(s); err != nil {
		return err
	}
	return ctx.Err()
}

func (s Signer) Close() {
	if v := s.state; v != nil {
		v.Lock()
		defer v.Unlock()
		clear(v.key)
		v.key = nil
	}
}

func (s Signer) Sign(ctx context.Context) ([]byte, error) {
	v := s.state
	if v == nil {
		return nil, ErrLocked
	}
	v.Lock()
	defer v.Unlock()
	if v.life.Err() != nil || len(v.key) != ed25519.PrivateKeySize {
		return nil, ErrLocked
	}
	key := v.key
	v.key = nil
	defer clear(key)
	signer, err := dsse.NewEnvelopeSigner(key)
	if err != nil {
		return nil, ErrInvalid
	}
	envelope, err := signer.SignPayload(ctx, v.typ, v.body)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(envelope)
	if err != nil || len(raw) > MaxEnvelope {
		return nil, ErrInvalid
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if err = v.life.Err(); err != nil {
		return nil, err
	}
	return raw, nil
}

func publicKey(pin string) (verifier, error) {
	if len(pin) != base64.StdEncoding.EncodedLen(ed25519.PublicKeySize) {
		return nil, ErrInvalid
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(pin)
	if err != nil || len(raw) != ed25519.PublicKeySize || base64.StdEncoding.EncodeToString(raw) != pin {
		return nil, ErrInvalid
	}
	return verifier(raw), nil
}

// KeyID derives the issuer identifier from a trusted public pin.
func KeyID(pin string) (string, error) {
	key, err := publicKey(pin)
	if err != nil {
		return "", err
	}
	return key.KeyID()
}

func decodedSize(value string, limit int) int {
	if len(value) == 0 || len(value) > base64.StdEncoding.EncodedLen(limit) {
		return 0
	}
	for _, codec := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding} {
		b, err := codec.Strict().DecodeString(value)
		if err == nil && len(b) <= limit && codec.EncodeToString(b) == value {
			return len(b)
		}
	}
	return 0
}

// Verify returns only DSSE's verified body. Freshness belongs to the caller.
func Verify(ctx context.Context, pin, typ string, raw []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !validType(typ) || len(raw) > MaxEnvelope || !utf8.Valid(raw) {
		return nil, ErrInvalid
	}
	key, err := publicKey(pin)
	if err != nil {
		return nil, err
	}
	id, err := key.KeyID()
	if err != nil {
		return nil, ErrInvalid
	}
	var envelope dsse.Envelope
	problems, err := strict.UnmarshalStrict(raw, &envelope)
	if err != nil || len(problems) != 0 || envelope.PayloadType != typ || len(envelope.Signatures) != 1 ||
		envelope.Signatures[0].KeyID != id || decodedSize(envelope.Signatures[0].Sig, ed25519.SignatureSize) != ed25519.SignatureSize ||
		decodedSize(envelope.Payload, MaxBody) == 0 {
		return nil, ErrInvalid
	}
	v, err := dsse.NewEnvelopeVerifier(key)
	if err != nil {
		return nil, ErrInvalid
	}
	accepted, body, err := v.VerifyAndDecode(ctx, &envelope)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || len(accepted) != 1 {
		return nil, ErrInvalid
	}
	return body, nil
}
