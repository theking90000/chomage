package review

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"strings"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

type Terminal struct {
	Out  io.Writer
	Line func(context.Context) (string, error)
}

// Prompts always go to the operator's terminal, even in JSON mode.
func privateTerminal() (Terminal, io.Closer, error) {
	f, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return Terminal{}, nil, errors.New("a private interactive terminal is required for installation")
	}
	if !term.IsTerminal(int(f.Fd())) {
		f.Close()
		return Terminal{}, nil, ErrDeclined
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
				return "", ErrDeclined
			}
			if n > 0 {
				break
			}
		}
		b, err := r.ReadSlice('\n')
		if err != nil {
			return "", ErrDeclined
		}
		return strings.TrimSpace(string(b)), ctx.Err()
	}
	return Terminal{Out: f, Line: line}, f, nil
}

// A matching deployment needs neither an interactive terminal nor an
// approval. Open a terminal only when actual input is missing.
func (t Terminal) Interactive(fn func(Terminal) error) error {
	if t.Line != nil {
		return fn(t)
	}
	session, f, err := privateTerminal()
	if err != nil {
		return err
	}
	defer f.Close()
	return fn(session)
}
