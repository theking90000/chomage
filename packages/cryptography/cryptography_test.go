package cryptography_test

import (
	"bytes"
	"io"
	"testing"

	"filippo.io/age"

	"github.com/theking90000/chomage/packages/cryptography"
)

func TestAgeInteroperability(t *testing.T) {
	first, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	second, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}

	// Cross a chunk boundary so a damaged final chunk follows valid plaintext.
	data := bytes.Repeat([]byte{0, 0xff}, 64<<10)
	sealed, err := cryptography.Encrypt(data, first.Recipient(), second.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	r, err := age.Decrypt(bytes.NewReader(sealed), first)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, data) {
		t.Fatal("age could not read the original bytes")
	}
	if got, err := cryptography.Decrypt(sealed, second); err != nil || !bytes.Equal(got, data) {
		t.Fatal("second recipient could not read the original bytes")
	}
	if got, err := cryptography.Decrypt(sealed[:len(sealed)-1], second); err == nil || got != nil {
		t.Fatal("truncated file must fail without returning partial plaintext")
	}

	// An independent age writer can produce a file larger than the library allows.
	var file bytes.Buffer
	w, err := age.Encrypt(&file, first.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(append(data, 0)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := cryptography.Decrypt(file.Bytes(), first); err == nil || got != nil {
		t.Fatal("oversized plaintext must fail without returning a prefix")
	}
}
