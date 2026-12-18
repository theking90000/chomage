// Package debian observes a single pinned machine over direct SSH. Its only
// remote operation runs the embedded read-only inventory script. Neither
// discovery nor inspection grants permission to change the machine.
package debian

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"net"
	"regexp"
	"strconv"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/theking90000/chomage/configuration/intent"
)

type Target struct {
	Address  string
	Port     uint16 // Zero selects port 22.
	HostKey  string // Canonical OpenSSH Ed25519 public key, no comment.
	Identity intent.Identity
	Arch     string
	Firmware string
}

var (
	ErrInvalidTarget  = errors.New("invalid or incomplete Debian target pins")
	ErrUnreachable    = errors.New("Debian SSH endpoint unreachable")
	ErrIdentity       = errors.New("Debian host or hardware identity mismatch")
	ErrAuthentication = errors.New("Debian SSH authentication failed")
	ErrIncomplete     = errors.New("incomplete Debian observation")
	ErrUnsupported    = errors.New("unsupported Debian machine")
)

//go:embed inspect.sh
var script []byte

const command = "exec /usr/bin/env -i PATH=/usr/sbin:/usr/bin:/sbin:/bin LC_ALL=C /bin/sh -eu -s"
const maxOutput = 1 << 20

var wholeDisk = regexp.MustCompile(`^/dev/((sd|vd|xvd)[a-z]{1,3}|nvme[0-9]+n[1-9][0-9]*|mmcblk[0-9]+)$`)

func validMAC(raw string) bool {
	m, err := net.ParseMAC(raw)
	return err == nil && len(m) == 6 && m.String() == raw && m[0]&1 == 0 && raw != "00:00:00:00:00:00"
}

func (t Target) validate(full bool) (ssh.PublicKey, error) {
	if !intent.Address(t.Address) || len(t.HostKey) > 160 {
		return nil, ErrInvalidTarget
	}
	pin, _, opts, rest, err := ssh.ParseAuthorizedKey([]byte(t.HostKey))
	if err != nil || len(opts) != 0 || len(rest) != 0 || pin.Type() != ssh.KeyAlgoED25519 ||
		string(ssh.MarshalAuthorizedKey(pin)) != t.HostKey+"\n" {
		return nil, ErrInvalidTarget
	}
	i := t.Identity
	if (full || i.UUID != "") && !intent.UUID(i.UUID) ||
		(full || i.MAC != "") && !validMAC(i.MAC) ||
		(full || i.Disk != "") && !wholeDisk.MatchString(i.Disk) ||
		(full || i.Bytes != 0) && (i.Bytes < 2<<30 || i.Bytes%512 != 0) ||
		(full || t.Arch != "") && t.Arch != "amd64" && t.Arch != "arm64" ||
		(full || t.Firmware != "") && t.Firmware != "bios" && t.Firmware != "uefi" {
		return nil, ErrInvalidTarget
	}
	if t.Arch != "" && t.Firmware != "" && !supportedPlatform(t.Arch, t.Firmware) {
		return nil, ErrUnsupported
	}
	return pin, nil
}

func supportedPlatform(arch, firmware string) bool {
	return arch == "amd64" && firmware == "bios" || arch == "arm64" && firmware == "uefi"
}

// Inspect requires a complete hardware identity, a pinned host key and the
// expected architecture and firmware. Errors always return zero Facts.
func Inspect(ctx context.Context, target Target, privateKey []byte) (Facts, error) {
	return inspect(ctx, target, privateKey, true, direct)
}

// Discover reports candidate enrollment facts for an explicit address and
// host key. Every additional supplied pin is enforced. Independently confirm
// these facts before recording the machine identity for future inspections.
func Discover(ctx context.Context, target Target, privateKey []byte) (Facts, error) {
	return inspect(ctx, target, privateKey, false, direct)
}

type dialFunc func(context.Context, string) (net.Conn, error)

func direct(ctx context.Context, address string) (net.Conn, error) {
	dialer := net.Dialer{Timeout: 5 * time.Second}
	return dialer.DialContext(ctx, "tcp", address)
}

func inspect(ctx context.Context, t Target, privateKey []byte, full bool, dial dialFunc) (Facts, error) {
	pin, err := t.validate(full)
	if err != nil {
		return Facts{}, err
	}
	if len(privateKey) == 0 || len(privateKey) > 64<<10 {
		return Facts{}, ErrAuthentication
	}
	signer, err := ssh.ParsePrivateKey(privateKey)
	if err != nil || signer.PublicKey().Type() == ssh.InsecureKeyAlgoDSA {
		return Facts{}, ErrAuthentication
	}
	if signer.PublicKey().Type() == ssh.KeyAlgoRSA {
		rsaSigner, ok := signer.(ssh.AlgorithmSigner)
		if !ok {
			return Facts{}, ErrAuthentication
		}
		signer, err = ssh.NewSignerWithAlgorithms(rsaSigner, []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256})
		if err != nil {
			return Facts{}, ErrAuthentication
		}
	}
	if t.Port == 0 {
		t.Port = 22
	}
	address := net.JoinHostPort(t.Address, strconv.Itoa(int(t.Port)))
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return Facts{}, err
	}
	conn, err := dial(ctx, address)
	if err != nil {
		return Facts{}, errors.Join(ErrUnreachable, ctx.Err())
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if conn.SetDeadline(deadline) != nil {
		return Facts{}, errors.Join(ErrIncomplete, ctx.Err())
	}
	data, err := probe(conn, address, pin, signer)
	if err != nil {
		return Facts{}, errors.Join(err, ctx.Err())
	}
	if err := ctx.Err(); err != nil {
		return Facts{}, err
	}
	return parse(t, data)
}

func probe(conn net.Conn, address string, pin ssh.PublicKey, signer ssh.Signer) ([]byte, error) {
	var mismatch, matched, attempted atomic.Bool
	alg := ssh.SupportedAlgorithms()
	cfg := ssh.ClientConfig{
		User:              "root",
		Config:            ssh.Config{KeyExchanges: alg.KeyExchanges, Ciphers: alg.Ciphers, MACs: alg.MACs},
		HostKeyAlgorithms: []string{ssh.KeyAlgoED25519},
		HostKeyCallback: func(name string, _ net.Addr, key ssh.PublicKey) error {
			if name != address || !bytes.Equal(key.Marshal(), pin.Marshal()) {
				mismatch.Store(true)
				return ErrIdentity
			}
			matched.Store(true)
			return nil
		},
		Auth: []ssh.AuthMethod{ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
			attempted.Store(true)
			return []ssh.Signer{signer}, nil
		})},
	}
	c, channels, requests, err := ssh.NewClientConn(conn, address, &cfg)
	if err != nil {
		var negotiation *ssh.AlgorithmNegotiationError
		if mismatch.Load() || errors.As(err, &negotiation) && negotiation.What == "host key" {
			return nil, ErrIdentity
		}
		if matched.Load() {
			return nil, ErrAuthentication
		}
		return nil, ErrIncomplete
	}
	client := ssh.NewClient(c, channels, requests)
	defer client.Close()
	if !matched.Load() || !attempted.Load() {
		return nil, ErrAuthentication
	}
	session, err := client.NewSession()
	if err != nil {
		return nil, ErrIncomplete
	}
	defer session.Close()
	out, diagnostic := bounded{conn: conn, limit: maxOutput}, bounded{conn: conn, limit: 8192}
	session.Stdin = bytes.NewReader(script)
	session.Stdout, session.Stderr = &out, &diagnostic
	err = session.Run(command)
	if mismatch.Load() {
		return nil, ErrIdentity
	}
	if err != nil || diagnostic.data.Len() != 0 {
		return nil, ErrIncomplete
	}
	return out.data.Bytes(), nil
}

// An oversized stream terminates the underlying connection immediately, so
// the peer cannot keep the session open by blocking an SSH copy goroutine.
type bounded struct {
	conn  net.Conn
	limit int
	data  bytes.Buffer
}

func (w *bounded) Write(p []byte) (int, error) {
	if len(p) > w.limit-w.data.Len() {
		w.conn.Close()
		return 0, ErrIncomplete
	}
	return w.data.Write(p)
}
