package gitaccess

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"net"
	"os"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

func TestSessionSigner(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(key, "")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "sign-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path, closeKey, err := serveKey(t.Context(), dir, pem.EncodeToMemory(block))
	if err != nil {
		t.Fatal(err)
	}
	defer closeKey()
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := agent.NewClient(conn)
	keys, err := client.List()
	if err != nil || len(keys) != 1 {
		t.Fatal("expected exactly one identity", err)
	}
	data := []byte("test")
	sig, err := client.Sign(keys[0], data)
	if err != nil || !ed25519.Verify(pub, data, sig.Blob) {
		t.Fatal("wrong session signer", err)
	}
	closeKey()
	if _, err := client.List(); err == nil {
		t.Fatal("retained signing authority")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("socket survived session")
	}
}
