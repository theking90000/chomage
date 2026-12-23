package editor

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"maps"
	"os"
	"testing"

	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/internal/review"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
)

func TestOpaqueKeyEdit(t *testing.T) {
	ctx := t.Context()
	c, keys, tx, remote := fixture(t)
	root := tx.checkout.Directory()
	current, err := resources.ReadFiles(root)
	must(t, err)
	input := make([]byte, 48)
	rand.Read(input)
	defer clear(input)
	input[0], input[1], input[len(input)-1] = 0, 0xff, '\n'
	var log bytes.Buffer
	ui := func(lines ...string) review.Terminal {
		terminal := answers(lines...)
		terminal.Out = &log
		return terminal
	}
	edit := func(lines ...string) (resources.Files, error) {
		t.Helper()
		r, w, err := os.Pipe()
		must(t, err)
		defer r.Close()
		_, err = w.Write(input)
		must(t, err)
		must(t, w.Close())
		stdin := os.Stdin
		os.Stdin = r
		defer func() { os.Stdin = stdin }()
		next, _, err := proposal(ctx, ui(lines...), current, c, keys, "key")
		return next, err
	}
	const name = "opaque-example"
	if _, err := edit("git-bootstrap"); err == nil {
		t.Fatal("accepted protected name")
	}
	created, err := edit(name)
	must(t, err)
	path, err := instance.Lookup(created, "Key", name)
	must(t, err)
	if path == "" || !bytes.Equal(created["beacon.yaml"], current["beacon.yaml"]) {
		t.Fatal("changed the original credential stream")
	}
	must(t, tx.publish(ctx, ui("yes"), current, created, c))
	if bytes.Contains(log.Bytes(), input) || bytes.Contains(log.Bytes(), []byte(base64.StdEncoding.EncodeToString(input))) ||
		!bytes.Contains(log.Bytes(), []byte("type: opaque")) {
		t.Fatal("unsafe or incomplete review")
	}

	// Recover using only the committed files and master password.
	keys.Close()
	t.Setenv("HOME", t.TempDir())
	keys, err = profile.OpenDesired(ctx, root, c)
	must(t, err)
	defer keys.Close()
	current, err = resources.ReadFiles(root)
	must(t, err)
	unchanged, err := edit(name)
	must(t, err)
	must(t, tx.publish(ctx, ui(), current, unchanged, c))
	if !maps.EqualFunc(unchanged, current, bytes.Equal) || remote.writes != 1 {
		t.Fatal("identical credential triggered another edit")
	}

	current[path] = bytes.Replace(current[path], []byte("type: opaque"), []byte("type: opaque # keep"), 1)
	input[3] ^= 0xff
	if _, err := edit(name, "no"); !errors.Is(err, review.ErrDeclined) {
		t.Fatal("rotation did not require consent")
	}
	rotated, err := edit(name, "yes")
	must(t, err)
	if bytes.Equal(rotated[path], current[path]) || !bytes.Contains(rotated[path], []byte("# keep")) ||
		!bytes.Equal(rotated["beacon.yaml"], current["beacon.yaml"]) || bytes.Contains(rotated[path], input) {
		t.Fatal("unsafe rotation or lost local edits")
	}
	if err := keys.CheckProposal(rotated, c, nil); err == nil {
		t.Fatal("changed an existing Key outside explicit rotation")
	}
}
