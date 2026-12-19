package recovery

import (
	"bytes"
	"errors"
	"strconv"
	"unicode/utf8"

	"filippo.io/age"
)

const (
	MinPassphrase = 16   // Unicode code points after trimming surrounding whitespace for the length check.
	MaxPassphrase = 4096 // Bytes, including spaces.
	scryptLogN    = 18
)

// Passphrase uses the age scrypt profile. Secret bytes are used verbatim.
// Read them from a private terminal or file descriptor, never a CLI argument.
func Passphrase(pass []byte) (age.Recipient, age.Identity, error) {
	if len(pass) > MaxPassphrase || !utf8.Valid(pass) || bytes.ContainsAny(pass, "\x00\r\n") || utf8.RuneCount(bytes.TrimSpace(pass)) < MinPassphrase {
		return nil, nil, errors.New("use a long, unique passphrase of at least 16 characters, up to 4096 UTF-8 bytes on one line")
	}
	r, err := age.NewScryptRecipient(string(pass))
	if err != nil {
		return nil, nil, errSeal
	}
	id, err := age.NewScryptIdentity(string(pass))
	if err != nil {
		return nil, nil, errSeal
	}
	r.SetWorkFactor(scryptLogN)
	id.SetMaxWorkFactor(scryptLogN)
	return r, id, nil
}

// Check the recipient policy before allowing any expensive password operation.
type scopedIdentity struct {
	age.Identity
	recipients int
}

func (s scopedIdentity) Unwrap(stanzas []*age.Stanza) ([]byte, error) {
	if len(stanzas) != s.recipients {
		return nil, errOpen
	}
	for _, entry := range stanzas {
		if _, password := s.Identity.(*age.ScryptIdentity); password {
			if len(stanzas) != 1 || entry.Type != "scrypt" || len(entry.Args) != 2 || entry.Args[1] != strconv.Itoa(scryptLogN) {
				return nil, errOpen
			}
		} else if entry.Type != "X25519" {
			return nil, errOpen
		}
	}
	return s.Identity.Unwrap(stanzas)
}
