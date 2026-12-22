package debian

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"github.com/theking90000/chomage/applications/core/api"
	"golang.org/x/crypto/ssh"
)

// ErrHostFingerprint is a syntax error detected before opening any connection.
var ErrHostFingerprint = fmt.Errorf("%w, invalid Ed25519 host fingerprint", ErrInvalidTarget)

// A complete ssh-keygen line may have no comment, "no comment" or user@host.
// Only root@host may omit the final algorithm label. Anchoring the entire
// line excludes additional keys, arbitrary text and other algorithms.
const (
	keygenHost    = `[A-Za-z0-9][A-Za-z0-9._-]{0,252}`
	keygenComment = `([A-Za-z_][A-Za-z0-9._-]{0,31}@` + keygenHost + `|no[ \t]+comment)`
)

var keygenHostLine = regexp.MustCompile(`^256[ \t]+(SHA256:[A-Za-z0-9+/]{43})[ \t]+` +
	`(root@` + keygenHost + `|(` + keygenComment + `[ \t]+)?\(ED25519\))$`)

func hostFingerprint(input string) (string, error) {
	if len(input) > 512 {
		return "", ErrHostFingerprint
	}
	if line := keygenHostLine.FindStringSubmatch(input); line != nil {
		input = line[1]
	}
	raw := strings.TrimPrefix(input, "SHA256:")
	if len(raw) != base64.RawStdEncoding.EncodedLen(sha256.Size) {
		return "", ErrHostFingerprint
	}
	digest, err := base64.RawStdEncoding.Strict().DecodeString(raw)
	if err != nil || len(digest) != sha256.Size || base64.RawStdEncoding.EncodeToString(digest) != raw {
		return "", ErrHostFingerprint
	}
	return "SHA256:" + raw, nil
}

// HostFingerprint returns the untrusted OpenSSH fingerprint of the Ed25519
// key that signed this key exchange. It stops before authentication, including
// SSH's "none" method. Port zero selects 22. Compare the result independently
// and call VerifyHost on a fresh connection before using any credential.
func HostFingerprint(ctx context.Context, address string, port uint16) (string, error) {
	return probeFingerprint(ctx, address, port, direct)
}

func probeFingerprint(ctx context.Context, address string, port uint16, dial dialFunc) (string, error) {
	key, err := exchangeHostKey(ctx, address, port, dial)
	if err != nil {
		return "", err
	}
	return ssh.FingerprintSHA256(key), nil
}

// VerifyHost returns a canonical Ed25519 host public key only after matching
// an OpenSSH fingerprint independently read at the provider console. Supply
// the SHA256: token, its unpadded digest or the corresponding ssh-keygen line.
// The direct IPv4 connection ends during key exchange, before authentication.
// Port zero selects 22. No SSH username, credential or command is supplied.
func VerifyHost(ctx context.Context, address string, port uint16, fingerprint string) (string, error) {
	return verifyHost(ctx, address, port, fingerprint, direct)
}

func verifyHost(ctx context.Context, address string, port uint16, fingerprint string, dial dialFunc) (string, error) {
	pin, err := hostFingerprint(fingerprint)
	if err != nil {
		return "", err
	}
	key, err := exchangeHostKey(ctx, address, port, dial)
	if err != nil {
		return "", err
	}
	if ssh.FingerprintSHA256(key) != pin {
		return "", ErrIdentity
	}
	return strings.TrimSuffix(string(ssh.MarshalAuthorizedKey(key)), "\n"), nil
}

// Return a private error from HostKeyCallback even on success. x/crypto/ssh
// verifies the host's signature first and only authenticates if the callback
// returns nil. The public key travels back through the typed handshake error.
type presentedHostKey struct{ key ssh.PublicKey }

func (*presentedHostKey) Error() string { return "host key observed, ending key exchange" }

func exchangeHostKey(ctx context.Context, address string, port uint16, dial dialFunc) (ssh.PublicKey, error) {
	if !coreapi.Address(address) || !netip.MustParseAddr(address).Is4() {
		return nil, ErrInvalidTarget
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var presented *presentedHostKey
	err := connect(ctx, Target{Address: address, Port: port}, dial, func(conn net.Conn, endpoint string) error {
		cfg := ssh.ClientConfig{
			Config:            transportConfig(),
			HostKeyAlgorithms: []string{ssh.KeyAlgoED25519},
			HostKeyCallback: func(name string, _ net.Addr, pub ssh.PublicKey) error {
				if name != endpoint || pub.Type() != ssh.KeyAlgoED25519 {
					return ErrIdentity
				}
				return &presentedHostKey{pub}
			},
		}
		c, _, _, err := ssh.NewClientConn(conn, endpoint, &cfg)
		if c != nil {
			c.Close()
			return ErrIncomplete
		}
		switch {
		case errors.As(err, &presented):
			return nil
		case errors.Is(err, ErrIdentity) || hostKeyNegotiationFailed(err):
			return ErrIdentity
		default:
			return ErrIncomplete
		}
	})
	if err != nil {
		return nil, err
	}
	if presented == nil || presented.key == nil {
		return nil, ErrIncomplete
	}
	return presented.key, nil
}
