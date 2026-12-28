// Package debian implements the pinned SSH and guest-side checks from
// main for one supported provisional OS. It owns no desired Debian state.
package debian

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/theking90000/chomage/packages/machine"
)

type Identity struct {
	UUID, MAC, Disk string
	Bytes           int64
}

var (
	ErrIdentity     = errors.New("provisional target identity mismatch")
	ErrIncomplete   = errors.New("incomplete Debian observation")
	ErrUnsupported  = errors.New("unsupported provisional system")
	ErrPrerequisite = errors.New("unsafe provisional boot")
	ErrStaging      = errors.New("boot image transfer failed")
	uuidPattern     = regexp.MustCompile(`^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)
)

func validUUID(id string) bool {
	return uuidPattern.MatchString(id) && id != "00000000-0000-0000-0000-000000000000" && id != "ffffffff-ffff-ffff-ffff-ffffffffffff"
}

func validMAC(raw string) bool {
	m, err := net.ParseMAC(raw)
	return err == nil && len(m) == 6 && m.String() == raw && m[0]&1 == 0 && raw != "00:00:00:00:00:00"
}

func validAddress(raw string) bool {
	a, err := netip.ParseAddr(raw)
	return err == nil && a.Is4() && a.IsGlobalUnicast() && a.String() == raw
}

func supportedFirmware(arch, firmware string) bool {
	return arch == "amd64" && (firmware == "bios" || firmware == "uefi") || arch == "arm64" && firmware == "uefi"
}

type Guest struct {
	target machine.SSH
	conn   net.Conn
	client *ssh.Client
	stop   func() bool
}

func (g *Guest) Close() {
	g.stop()
	g.client.Close()
}

func Open(ctx context.Context, t machine.SSH, key []byte) (*Guest, error) {
	if t.Port == 0 {
		t.Port = 22
	}
	if t.User == "" {
		t.User = "root"
	}
	if t.User != "root" && t.User != "debian" {
		return nil, ErrUnsupported
	}
	pin, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(t.HostKey))
	if err != nil || len(options) != 0 || len(rest) != 0 || pin.Type() != ssh.KeyAlgoED25519 || string(ssh.MarshalAuthorizedKey(pin)) != t.HostKey+"\n" {
		return nil, ErrIdentity
	}
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil || signer.PublicKey().Type() == ssh.InsecureKeyAlgoDSA {
		return nil, ErrIdentity
	}
	if signer.PublicKey().Type() == ssh.KeyAlgoRSA {
		rsa, ok := signer.(ssh.AlgorithmSigner)
		if !ok {
			return nil, ErrIdentity
		}
		signer, err = ssh.NewSignerWithAlgorithms(rsa, []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256})
		if err != nil {
			return nil, ErrIdentity
		}
	}
	address := net.JoinHostPort(t.Address, strconv.Itoa(int(t.Port)))
	raw, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, ErrIncomplete
	}
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	ok := false
	defer func() {
		if !ok {
			stop()
			raw.Close()
		}
	}()
	if raw.SetDeadline(time.Now().Add(25*time.Second)) != nil {
		return nil, ErrIncomplete
	}
	alg := ssh.SupportedAlgorithms()
	var attempted atomic.Bool
	cfg := &ssh.ClientConfig{
		Config:            ssh.Config{KeyExchanges: alg.KeyExchanges, Ciphers: alg.Ciphers, MACs: alg.MACs},
		User:              t.User,
		HostKeyAlgorithms: []string{ssh.KeyAlgoED25519},
		HostKeyCallback:   ssh.FixedHostKey(pin),
		Auth: []ssh.AuthMethod{ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
			attempted.Store(true)
			return []ssh.Signer{signer}, nil
		})},
	}
	c, ch, requests, err := ssh.NewClientConn(raw, address, cfg)
	if err != nil || !attempted.Load() {
		return nil, ErrIdentity
	}
	ok = true
	return &Guest{t, raw, ssh.NewClient(c, ch, requests), stop}, nil
}

// Both programs are fixed. No user-controlled text is interpolated.
func (g *Guest) command(program string) string {
	prefix := "exec "
	if g.target.User == "debian" {
		prefix += "/usr/bin/sudo -n -- "
	}
	return prefix + `/usr/bin/env -i PATH=/usr/sbin:/usr/bin:/sbin:/bin LC_ALL=C SSH_CONNECTION="$SSH_CONNECTION" ` + program
}

func (g *Guest) Inspect() (Facts, error) {
	if g.conn.SetDeadline(time.Now().Add(25*time.Second)) != nil {
		return Facts{}, ErrIncomplete
	}
	session, err := g.client.NewSession()
	if err != nil {
		return Facts{}, ErrIncomplete
	}
	defer session.Close()
	out, diagnostic := bounded{conn: g.conn, limit: maxOutput}, bounded{conn: g.conn, limit: 8192}
	session.Stdin = bytes.NewReader(script)
	session.Stdout, session.Stderr = &out, &diagnostic
	if session.Run(g.command(inspectProgram)) != nil || diagnostic.data.Len() != 0 {
		return Facts{}, ErrIncomplete
	}
	// Reviewing the inventory may take longer than running the probe.
	// The context still closes the connection on cancellation.
	if g.conn.SetDeadline(time.Time{}) != nil {
		return Facts{}, ErrIncomplete
	}
	return parse(g.target, out.data.Bytes())
}

//go:embed inspect.sh
var inventory []byte

//go:embed secureboot.py
var secureBootProbe string

//go:embed grub.py
var grubProbe string

var bootProbes = secureBootProbe + "\n" + grubProbe
var script = bytes.Replace(inventory, []byte("# BOOT_PROBES"), []byte(bootProbes), 1)

const inspectProgram = "/bin/sh -eu -s"

const maxOutput = 1 << 20

var wholeDisk = regexp.MustCompile(`^/dev/((sd|vd|xvd)[a-z]{1,3}|nvme[0-9]+n[1-9][0-9]*|mmcblk[0-9]+)$`)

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
