// Package profile unlocks one instance for the lifetime of a single command.
package profile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/theking90000/chomage/integrations/recovery"
	"golang.org/x/term"
)

// Confirm only when creating the master password interactively.
func password(confirm bool) ([]byte, error) {
	number := os.Getenv("CHOMAGE_PASSPHRASE_FD")
	if pass, ok := os.LookupEnv("CHOMAGE_PASSPHRASE"); ok {
		if number != "" {
			return nil, errors.New("set only one of CHOMAGE_PASSPHRASE and CHOMAGE_PASSPHRASE_FD")
		}
		if pass == "" {
			return nil, errors.New("CHOMAGE_PASSPHRASE is empty")
		}
		return []byte(pass), nil
	}
	if number != "" {
		fd, err := strconv.Atoi(number)
		if err != nil || fd < 3 || fd > 65535 {
			return nil, errors.New("invalid passphrase descriptor")
		}
		f := os.NewFile(uintptr(fd), "passphrase")
		if f == nil {
			return nil, errors.New("unavailable passphrase descriptor")
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, recovery.MaxPassphrase+2))
		if err != nil || len(b) > recovery.MaxPassphrase+1 {
			clear(b)
			return nil, errors.New("cannot read passphrase descriptor")
		}
		return bytes.TrimSuffix(b, []byte("\n")), nil
	}
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, errors.New("use a terminal, CHOMAGE_PASSPHRASE or CHOMAGE_PASSPHRASE_FD")
	}
	defer tty.Close()
	prompt := func(question string) ([]byte, error) {
		fmt.Fprint(tty, question+" ")
		b, err := term.ReadPassword(int(tty.Fd()))
		fmt.Fprintln(tty)
		if err != nil {
			return nil, errors.New("private input interrupted")
		}
		return b, nil
	}
	pass, err := prompt("Master passphrase")
	if err != nil {
		return nil, err
	}
	if confirm {
		again, err := prompt("Confirm master passphrase")
		defer clear(again)
		if err != nil || !bytes.Equal(pass, again) {
			clear(pass)
			return nil, errors.New("passphrases did not match")
		}
	}
	return pass, nil
}
