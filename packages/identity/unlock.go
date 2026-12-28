package identity

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"filippo.io/age"
	"filippo.io/age/armor"
	"golang.org/x/term"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/theking90000/chomage/packages/cryptography"
)

func unlock(obj *unstructured.Unstructured, input *bufio.Reader) (age.Identity, error) {
	name := obj.GetName()
	mode, _, _ := unstructured.NestedString(obj.Object, "spec", "encryptionMode")
	value, _, _ := unstructured.NestedString(obj.Object, "spec", "identity")
	var plaintext []byte
	switch mode {
	case "none":
		slog.Warn("Plaintext age identity is visible to every repository and inventory reader", "identity", name)
		plaintext = []byte(value)
	case "passphrase":
		sealed, err := io.ReadAll(armor.NewReader(strings.NewReader(value)))
		if err != nil {
			return nil, errors.New("expected an armored age file")
		}
		key, err := passphrase(name, input)
		if err != nil || key == nil {
			return nil, err
		}
		plaintext, err = cryptography.Decrypt(sealed, key)
		if err != nil {
			return nil, errors.New("cannot decrypt identity with supplied passphrase")
		}
	default:
		return nil, errors.New("invalid encryption mode")
	}
	defer clear(plaintext)
	return parseIdentity(bytes.NewReader(plaintext))
}

func parseIdentity(r io.Reader) (age.Identity, error) {
	ids, err := age.ParseIdentities(r)
	if err != nil || len(ids) != 1 {
		return nil, errors.New("expected one age identity")
	}
	return ids[0], nil
}

func passphrase(name string, input *bufio.Reader) (*age.ScryptIdentity, error) {
	password, ok := os.LookupEnv("CHOMAGE_IDENTITY_" + name)
	if !ok {
		fmt.Fprintf(os.Stderr, "Passphrase for Identity/%s (Enter to skip): ", name)
		var line []byte
		var err error
		if fd := int(os.Stdin.Fd()); term.IsTerminal(fd) {
			line, err = term.ReadPassword(fd)
			fmt.Fprintln(os.Stderr)
		} else {
			line, err = input.ReadBytes('\n')
		}
		defer clear(line)
		if err != nil && !(err == io.EOF && len(line) > 0) {
			return nil, errors.New("cannot read passphrase from stdin")
		}
		password = strings.TrimSuffix(strings.TrimSuffix(string(line), "\n"), "\r")
	}
	if password == "" {
		return nil, nil
	}
	key, err := age.NewScryptIdentity(password)
	if err != nil {
		return nil, errors.New("expected a nonempty passphrase")
	}
	// Bound work requested by an input file to age's default encryption cost.
	key.SetMaxWorkFactor(18)
	return key, nil
}
