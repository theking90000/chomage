// Package debian observes a single pinned machine over direct SSH.
// BootRAM is a separate, disruptive handoff requiring prior authorization.
// Neither discovery nor inspection grants permission to change the machine.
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
	User     string // Empty or root, or debian with existing passwordless sudo.
	HostKey  string // Canonical OpenSSH Ed25519 public key, no comment.
	Identity intent.Identity
	Arch     string
	Firmware string
	Link     string // Provisioning uplink. Optional only during discovery.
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
var inventory []byte

//go:embed grub.py
var grubProbe []byte

var script = bytes.Replace(inventory, []byte("# GRUB_PROBE"), grubProbe, 1)

const inspectProgram = "/bin/sh -eu -s"

// program is constant embedded code. The remote login shell expands only
// sshd's SSH_CONNECTION before sudo can discard it. No user arguments,
// inherited PATH, agent, interactive password prompt or privilege changes.
func (t Target) command(program string) string {
	prefix := "exec "
	if t.User == "debian" {
		prefix += "/usr/bin/sudo -n -- "
	}
	return prefix + `/usr/bin/env -i PATH=/usr/sbin:/usr/bin:/sbin:/bin LC_ALL=C SSH_CONNECTION="$SSH_CONNECTION" ` + program
}

func (t Target) port() uint16 {
	if t.Port == 0 {
		return 22
	}
	return t.Port
}

func (t Target) user() string {
	if t.User == "" {
		return "root"
	}
	return t.User
}

const maxOutput = 1 << 20

var wholeDisk = regexp.MustCompile(`^/dev/((sd|vd|xvd)[a-z]{1,3}|nvme[0-9]+n[1-9][0-9]*|mmcblk[0-9]+)$`)

func validMAC(raw string) bool {
	m, err := net.ParseMAC(raw)
	return err == nil && len(m) == 6 && m.String() == raw && m[0]&1 == 0 && raw != "00:00:00:00:00:00"
}

func (t Target) validate(full bool) (ssh.PublicKey, error) {
	if !intent.Address(t.Address) || len(t.HostKey) > 160 || t.User != "" && t.User != "root" && t.User != "debian" {
		return nil, ErrInvalidTarget
	}
	pin, _, opts, rest, err := ssh.ParseAuthorizedKey([]byte(t.HostKey))
	if err != nil || len(opts) != 0 || len(rest) != 0 || pin.Type() != ssh.KeyAlgoED25519 ||
		string(ssh.MarshalAuthorizedKey(pin)) != t.HostKey+"\n" {
		return nil, ErrInvalidTarget
	}
	i := t.Identity
	if (full || t.Link != "") && !uplink(t.Link) ||
		(full || i.UUID != "") && !intent.UUID(i.UUID) ||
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
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	var facts Facts
	err := withSSH(ctx, t, privateKey, full, dial, func(r remote) error {
		var err error
		facts, err = r.observe()
		return err
	})
	if err != nil {
		return Facts{}, err
	}
	return facts, nil
}

type remote struct {
	client *ssh.Client
	conn   net.Conn
	target Target
}

func withSSH(ctx context.Context, t Target, privateKey []byte, full bool, dial dialFunc, use func(remote) error) error {
	pin, err := t.validate(full)
	if err != nil {
		return err
	}
	if len(privateKey) == 0 || len(privateKey) > 64<<10 {
		return ErrAuthentication
	}
	signer, err := ssh.ParsePrivateKey(privateKey)
	if err != nil || signer.PublicKey().Type() == ssh.InsecureKeyAlgoDSA {
		return ErrAuthentication
	}
	if signer.PublicKey().Type() == ssh.KeyAlgoRSA {
		rsaSigner, ok := signer.(ssh.AlgorithmSigner)
		if !ok {
			return ErrAuthentication
		}
		signer, err = ssh.NewSignerWithAlgorithms(rsaSigner, []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256})
		if err != nil {
			return ErrAuthentication
		}
	}
	t.User = t.user()
	return connect(ctx, t, dial, func(conn net.Conn, address string) error {
		return authenticate(conn, address, t, pin, signer, use)
	})
}

func connect(ctx context.Context, t Target, dial dialFunc, use func(net.Conn, string) error) error {
	address := net.JoinHostPort(t.Address, strconv.Itoa(int(t.port())))
	if err := ctx.Err(); err != nil {
		return err
	}
	conn, err := dial(ctx, address)
	if err != nil {
		return errors.Join(ErrUnreachable, ctx.Err())
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if conn.SetDeadline(deadline) != nil {
		return errors.Join(ErrIncomplete, ctx.Err())
	}
	err = use(conn, address)
	return errors.Join(err, ctx.Err())
}

func transportConfig() ssh.Config {
	alg := ssh.SupportedAlgorithms()
	return ssh.Config{KeyExchanges: alg.KeyExchanges, Ciphers: alg.Ciphers, MACs: alg.MACs}
}

func hostKeyNegotiationFailed(err error) bool {
	var negotiation *ssh.AlgorithmNegotiationError
	return errors.As(err, &negotiation) && negotiation.What == "host key"
}

func authenticate(conn net.Conn, address string, t Target, pin ssh.PublicKey, signer ssh.Signer, use func(remote) error) error {
	var mismatch, matched, attempted atomic.Bool
	cfg := ssh.ClientConfig{
		User:              t.User,
		Config:            transportConfig(),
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
		if mismatch.Load() || hostKeyNegotiationFailed(err) {
			return ErrIdentity
		}
		if matched.Load() {
			return ErrAuthentication
		}
		return ErrIncomplete
	}
	client := ssh.NewClient(c, channels, requests)
	defer client.Close()
	if !matched.Load() || !attempted.Load() {
		return ErrAuthentication
	}
	err = use(remote{client, conn, t})
	if mismatch.Load() {
		return errors.Join(err, ErrIdentity)
	}
	return err
}

func (r remote) observe() (Facts, error) {
	session, err := r.client.NewSession()
	if err != nil {
		return Facts{}, ErrIncomplete
	}
	defer session.Close()
	out, diagnostic := bounded{conn: r.conn, limit: maxOutput}, bounded{conn: r.conn, limit: 8192}
	session.Stdin = bytes.NewReader(script)
	session.Stdout, session.Stderr = &out, &diagnostic
	if session.Run(r.target.command(inspectProgram)) != nil || diagnostic.data.Len() != 0 {
		return Facts{}, ErrIncomplete
	}
	return parse(r.target, out.data.Bytes())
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
