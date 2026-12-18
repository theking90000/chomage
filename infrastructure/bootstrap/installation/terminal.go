package installation

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/debian"
)

var errCancelled = errors.New("installation cancelled, review the last published checkpoint before continuing")

type terminal struct {
	out  io.Writer
	line func(context.Context) (string, error)
}

// Installation consent is interactive and local. Piped stdin, command-line
// arguments and Git resources cannot supply a confirmation.
func privateTerminal() (terminal, io.Closer, error) {
	f, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return terminal{}, nil, errors.New("a private interactive terminal is required for installation")
	}
	if !term.IsTerminal(int(f.Fd())) {
		f.Close()
		return terminal{}, nil, errCancelled
	}
	r := bufio.NewReaderSize(f, 1024)
	line := func(ctx context.Context) (string, error) {
		p := []unix.PollFd{{Fd: int32(f.Fd()), Events: unix.POLLIN}}
		for r.Buffered() == 0 {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			n, err := unix.Poll(p, 250)
			if err == unix.EINTR {
				continue
			}
			if err != nil || n > 0 && p[0].Revents != unix.POLLIN {
				return "", errCancelled
			}
			if n > 0 {
				break
			}
		}
		b, err := r.ReadSlice('\n')
		if err != nil {
			return "", errCancelled
		}
		return strings.TrimSpace(string(b)), ctx.Err()
	}
	return terminal{out: f, line: line}, f, nil
}

func (t terminal) ask(ctx context.Context, question string) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if _, err := fmt.Fprint(t.out, question, " "); err != nil {
		return "", errCancelled
	}
	answer, err := t.line(ctx)
	if err != nil {
		return "", err
	}
	return answer, ctx.Err()
}

func (t terminal) confirm(ctx context.Context, description, phrase string) error {
	value, err := t.ask(ctx, fmt.Sprintf("\n%s\nType %q to continue, or press Enter to stop.", description, phrase))
	if err != nil {
		return err
	}
	if value != phrase {
		return errCancelled
	}
	return nil
}

var errAddress = errors.New("enter an IPv4 address like 192.0.2.10 or 192.0.2.10:2222")

// Numeric, direct targets avoid workstation SSH aliases and DNS changes.
func parseAddress(raw string) (string, uint16, error) {
	host, port := raw, "22"
	if strings.Contains(raw, ":") {
		var err error
		host, port, err = net.SplitHostPort(raw)
		if err != nil {
			return "", 0, errAddress
		}
	}
	ip, err := netip.ParseAddr(host)
	n, e := strconv.ParseUint(port, 10, 16)
	if err != nil || !ip.Is4() || !intent.Address(host) || e != nil || n == 0 || strconv.FormatUint(n, 10) != port {
		return "", 0, errAddress
	}
	return host, uint16(n), nil
}

type hostProbe func(context.Context, string, uint16) (string, error)
type hostVerification func(context.Context, string, uint16, string) (string, error)

func (t terminal) machine(ctx context.Context, first bool) (string, debian.Target, error) {
	var candidate debian.Target
	question := "Worker name"
	if first {
		question = "First control plane name [beacon]"
	}
	name, err := t.ask(ctx, question)
	if err != nil {
		return "", candidate, err
	}
	if first && name == "" {
		name = "beacon"
	}
	if !intent.Name(name) {
		return "", candidate, errors.New("choose a short DNS label for the machine")
	}
	address, err := t.ask(ctx, "Fresh Debian guest IPv4 address, optionally followed by an SSH port")
	if err != nil {
		return "", candidate, err
	}
	candidate.Address, candidate.Port, err = parseAddress(address)
	if err != nil {
		return "", debian.Target{}, err
	}
	candidate, err = t.account(ctx, candidate)
	return name, candidate, err
}

func (t terminal) account(ctx context.Context, candidate debian.Target) (debian.Target, error) {
	if candidate.Port == 0 {
		candidate.Port = 22
	}
	if candidate.User == "" {
		user, err := t.ask(ctx, "Account with the machine public key, debian with passwordless sudo or root [debian]")
		if err != nil {
			return debian.Target{}, err
		}
		if user == "" {
			user = "debian"
		}
		candidate.User = user
	}
	if candidate.User != "debian" && candidate.User != "root" {
		return debian.Target{}, errors.New("use the debian or root account")
	}
	return candidate, nil
}

func (t terminal) verifyCandidate(ctx context.Context, probe hostProbe, verify hostVerification, candidate debian.Target) (debian.Target, error) {
	candidate, err := t.account(ctx, candidate)
	if err != nil {
		return debian.Target{}, err
	}
	offered, err := probe(ctx, candidate.Address, candidate.Port)
	if err != nil {
		return debian.Target{}, err
	}
	const prompt = "Trust this key on first use? [y/N] Or paste an independent SHA256 fingerprint, bare digest or Ed25519 line."
	question := fmt.Sprintf("SSH host %s:%d presented this unverified Ed25519 fingerprint\n%s\nFor an independent check, run ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub on the guest console.\n%s", candidate.Address, candidate.Port, offered, prompt)
	for {
		pin, err := t.ask(ctx, question)
		if err != nil {
			return debian.Target{}, err
		}
		switch strings.ToLower(strings.TrimSpace(pin)) {
		case "", "n", "no", "stop":
			return debian.Target{}, errCancelled
		case "y", "yes":
			pin = offered
		}
		// VerifyHost performs another signed exchange before any client key
		// is used. Even an independent pin cannot approve a changed host.
		candidate.HostKey, err = verify(ctx, candidate.Address, candidate.Port, pin)
		if err == debian.ErrHostFingerprint {
			question = "Invalid fingerprint. Replace <digest> with 43 unpadded base64 characters.\n256 SHA256:<digest> root@host (ED25519)\n" + prompt
			continue
		}
		if err != nil {
			return debian.Target{}, err
		}
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(candidate.HostKey))
		if err != nil || key.Type() != ssh.KeyAlgoED25519 || string(ssh.MarshalAuthorizedKey(key)) != candidate.HostKey+"\n" || ssh.FingerprintSHA256(key) != offered {
			return debian.Target{}, debian.ErrIdentity
		}
		return candidate, nil
	}
}
