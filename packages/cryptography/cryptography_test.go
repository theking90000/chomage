package cryptography_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/secure-systems-lab/go-securesystemslib/dsse"
	c "github.com/theking90000/chomage/packages/cryptography"
)

func life(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal("unexpected operation failure")
	}
}

func TestSession(t *testing.T) {
	ctx := life(t)
	b := c.Binding{Purpose: "fixture/v1", Context: map[string]string{"scope": "test"}}
	o, pin, err := c.NewSession(ctx, b)
	check(t, err)
	defer o.Close()
	if _, err = json.Marshal(o); err == nil || fmt.Sprintf("%#v", o) != "[private]" {
		t.Fatal("exposed handle")
	}
	data := bytes.Repeat([]byte{9}, c.MaxData)
	if _, err = c.Seal(ctx, b, data, pin, pin); err == nil {
		t.Fatal("duplicate")
	}
	if _, err = c.Seal(ctx, b, append(data, 1), pin); err == nil {
		t.Fatal("overflow")
	}
	b.Context["request"] = "a"
	sealed, err := c.Seal(ctx, b, data, pin)
	check(t, err)
	reject := func(raw []byte) {
		t.Helper()
		if got, err := o.Open(ctx, b, raw); err == nil || got != nil {
			t.Fatal("unexpected disclosure")
		}
	}
	reject(sealed)
	check(t, o.Bind(b))
	b.Context["request"] = "b"
	if o.Bind(b) == nil {
		t.Fatal("rebind")
	}
	reject(sealed)
	b.Context["request"] = "a"
	reject(sealed[:len(sealed)-1])
	reject(append(bytes.Clone(sealed), 0))
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			got, err := o.Open(ctx, b, sealed)
			if err == nil && bytes.Equal(got, data) {
				wins.Add(1)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("expected one successful use")
	}
}

func TestInteroperability(t *testing.T) {
	key, err := age.GenerateHybridIdentity()
	check(t, err)
	pin := key.Recipient().String()
	ctx, cancel := context.WithCancel(life(t))
	defer cancel()
	b := c.Binding{Purpose: "fixture/v1", Context: map[string]string{"scope": "test"}}
	load := func(context.Context) ([]byte, error) { return []byte(key.String()), nil }
	o, err := c.LoadOpener(ctx, "test", pin, []c.Binding{b}, load)
	check(t, err)
	defer o.Close()
	sealed, err := c.Seal(ctx, b, []byte("abc"), pin)
	check(t, err)
	r, err := age.Decrypt(bytes.NewReader(sealed), key)
	check(t, err)
	raw, err := io.ReadAll(r)
	check(t, err)
	const fixture = `{"version":1,"purpose":"fixture/v1","context":{"scope":"test"},"data":"YWJj"}`
	if string(raw) != fixture {
		t.Fatal("incorrect encoding")
	}
	for _, msg := range []string{fixture, fixture + " ", `{"version":1,` + fixture[1:]} {
		var buf bytes.Buffer
		w, err := age.Encrypt(&buf, key.Recipient())
		check(t, err)
		_, err = io.WriteString(w, msg)
		check(t, err)
		check(t, w.Close())
		got, err := o.Open(ctx, b, buf.Bytes())
		if (msg == fixture) != (err == nil && string(got) == "abc") {
			t.Fatal("incorrect framing decision")
		}
	}
	cancel()
	if got, err := o.Open(t.Context(), b, sealed); err == nil || got != nil {
		t.Fatal("cancelled scope")
	}
}

type checkout struct {
	ID             c.Identity
	Record, Sealed []byte
}

func TestRecovery(t *testing.T) {
	ctx := life(t)
	b := c.Binding{Purpose: "fixture/v1", Context: map[string]string{"scope": "test"}}
	var x checkout
	if os.Getenv("CHOMAGE_TEST_COLD") == "1" {
		input := bufio.NewReader(os.Stdin)
		password, err := input.ReadString('\n')
		check(t, err)
		check(t, json.NewDecoder(input).Decode(&x))
		var retained c.Opener
		check(t, c.WithOpener(ctx, x.ID, x.Record, strings.TrimSuffix(password, "\n"), []c.Binding{b}, func(o c.Opener) error {
			retained = o
			got, err := o.Open(ctx, b, x.Sealed)
			if err != nil || string(got) != "abc" {
				t.Fatal("recovery")
			}
			return nil
		}))
		if _, err := retained.Open(ctx, b, x.Sealed); err == nil {
			t.Fatal("retained handle")
		}
		return
	}
	password := rand.Text()
	id, record, err := c.Provision(ctx, c.Recovery, "test", password)
	check(t, err)
	key, err := age.GenerateHybridIdentity()
	check(t, err)
	sealed, err := c.Seal(ctx, b, []byte("abc"), id.Pin, key.Recipient().String())
	check(t, err)
	r, err := age.Decrypt(bytes.NewReader(sealed), key)
	check(t, err)
	_, err = io.ReadAll(r)
	check(t, err)
	next := rand.Text()
	updated, err := c.Rewrap(ctx, id, record, password, next)
	check(t, err)
	if _, err = c.Rewrap(ctx, id, updated, password, next); err == nil {
		t.Fatal("old password")
	}
	// Simulate only the trusted backup and operator input reaching a replacement process.
	input, err := json.Marshal(checkout{id, updated, sealed})
	check(t, err)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRecovery$")
	cmd.Env = []string{"CHOMAGE_TEST_COLD=1"}
	cmd.Stdin = io.MultiReader(strings.NewReader(next+"\n"), bytes.NewReader(input))
	check(t, cmd.Run())
}

func TestTypedSignature(t *testing.T) {
	ctx := life(t)
	password := rand.Text()
	id, record, err := c.Provision(ctx, c.Approval, "test", password)
	check(t, err)
	body := []byte{255, 254, 0}
	reviewed := bytes.Clone(body)
	const typ = "application/example"
	var raw []byte
	check(t, c.WithSigner(ctx, id, record, password, typ, body, func(s c.Signer) error {
		body[0] = 0
		raw, err = s.Sign(ctx)
		check(t, err)
		if _, err = s.Sign(ctx); err == nil {
			t.Fatal("reused authorization")
		}
		return nil
	}))
	verify := func(typ string, raw []byte, want bool) {
		t.Helper()
		got, err := c.Verify(ctx, id.Pin, typ, raw)
		if (err == nil) != want || (want && !bytes.Equal(got, reviewed)) || (!want && got != nil) {
			t.Fatal("signature decision")
		}
	}
	verify(typ, raw, true)
	verify("application/other", raw, false)
	verify(typ, append([]byte(`{"payload":"","payload":null,`), raw[1:]...), false)
	var envelope dsse.Envelope
	check(t, json.Unmarshal(raw, &envelope))
	sig, err := base64.StdEncoding.DecodeString(envelope.Signatures[0].Sig)
	check(t, err)
	envelope.Payload = base64.URLEncoding.EncodeToString(reviewed)
	envelope.Signatures[0].Sig = base64.URLEncoding.EncodeToString(sig)
	url, err := json.Marshal(envelope)
	check(t, err)
	verify(typ, url, true)
	envelope.Signatures[0].KeyID = ""
	altered, err := json.Marshal(envelope)
	check(t, err)
	verify(typ, altered, false)
}
