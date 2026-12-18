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

func (t terminal) verifyCandidate(ctx context.Context, verify hostVerification, candidate debian.Target) (debian.Target, error) {
	candidate, err := t.account(ctx, candidate)
	if err != nil {
		return debian.Target{}, err
	}
	const prompt = "Paste the SHA256 fingerprint, its bare digest or the Ed25519 output line. Press Enter to stop."
	question := fmt.Sprintf("Verify %s at the provider console. Run ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub\n%s", candidate.Address, prompt)
	for {
		pin, err := t.ask(ctx, question)
		if err != nil {
			return debian.Target{}, err
		}
		if strings.TrimSpace(pin) == "" {
			return debian.Target{}, errCancelled
		}
		candidate.HostKey, err = verify(ctx, candidate.Address, candidate.Port, pin)
		if err == debian.ErrHostFingerprint {
			question = "Invalid fingerprint format. Replace <digest> with the 43 unpadded base64 characters from the console.\n256 SHA256:<digest> root@host (ED25519)\n" + prompt
			continue
		}
		if err != nil {
			return debian.Target{}, err
		}
		return candidate, nil
	}
}
