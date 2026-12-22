package host

import (
	"bytes"
	"os"
)

// Both supported hosts expose inherited file descriptors under /dev/fd.
const ChildFile = "/dev/fd/3"

// CredentialPipe gives the client only the read end. Closing it also unblocks the
// writer if the command fails to start or exits without reading the data.
func CredentialPipe(b []byte) (*os.File, error) {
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
