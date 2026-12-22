// Package host provides filesystem operations for the CLI workstation.
package host

import (
	"bytes"
	"os"

	"golang.org/x/sys/unix"
)

const ChildFile = "/dev/fd/3"

func RenameExclusive(dir int, from, to string) error {
	return unix.RenameatxNp(dir, from, dir, to, unix.RENAME_EXCL)
}

func ScratchBase() (string, error) {
	// Keep paths canonical and short enough for the signing socket.
	return "/private/tmp", nil
}

// Seal gives the client only the read end. Closing it also unblocks the
// writer if the command fails to start or exits without reading the data.
func Seal(b []byte) (*os.File, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	data := bytes.Clone(b)
	go func() {
		defer w.Close()
		defer clear(data)
		_, _ = w.Write(data)
	}()
	return r, nil
}
