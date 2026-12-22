package host

import (
	"os"
	"os/exec"
	"testing"
)

func TestChildCredential(t *testing.T) {
	const data = "test payload"
	f, err := CredentialPipe([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// WriteAt fails even on a writable pipe because pipes cannot seek.
	if _, err := f.Write([]byte("X")); err == nil {
		t.Fatal("client descriptor allows writes")
	}
	cmd := exec.Command("/bin/cat", ChildFile)
	cmd.ExtraFiles = []*os.File{f}
	if b, err := cmd.Output(); err != nil || string(b) != data {
		t.Fatalf("child could not read credential, err=%v", err)
	}
}
