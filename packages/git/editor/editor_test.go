package editor_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v6/plumbing/object"

	"github.com/theking90000/chomage/packages/git/editor"
)

type repo string

func (r repo) git(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = string(r)
	cmd.Env = []string{"HOME=" + cmd.Dir, "GIT_CONFIG_NOSYSTEM=1", "LC_ALL=C"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func (r repo) write(t *testing.T, name, data string) {
	t.Helper()
	p := filepath.Join(string(r), name)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func initRepo(t *testing.T) repo {
	t.Helper()
	r := repo(t.TempDir())
	r.git(t, "init", "-b", "main")
	r.git(t, "config", "user.name", "Test")
	r.git(t, "config", "user.email", "test@example.invalid")
	return r
}

func (r repo) commit(t *testing.T) string {
	t.Helper()
	r.git(t, "add", ".")
	r.git(t, "commit", "-m", "Test inventory")
	return strings.TrimSpace(r.git(t, "rev-parse", "HEAD"))
}

func diff(t *testing.T, s *editor.Session) []byte {
	t.Helper()
	patch, err := s.ToDiff()
	if err != nil {
		t.Fatal(err)
	}
	return patch
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

const welcome = `apiVersion: example.org/v1
kind: Message
metadata: {name: welcome}
`

var id = editor.ID{APIVersion: "example.org/v1", Kind: "Message", Name: "welcome"}

func TestPatchAppliesToPinnedCommit(t *testing.T) {
	const path = "team/notes.yml"
	const left = "# first\napiVersion: example.org/v2\nkind: Message\nmetadata: { name: welcome }\nspec: {message: Later}\n"
	const middle = `---
apiVersion: example.org/v1
kind: Message
metadata: {name: welcome, labels: {team: west}}
spec:
  message: "Hello" # greeting
  translations: {de: Hallo, nl: Hoi}
  regions: [one, two]
`
	const right = "---\n# last\napiVersion: example.org/v1\nkind: Message\nmetadata: {name: last}\nspec: {message:  'End'}"
	r := initRepo(t)
	const removed = "---\napiVersion: example.org/v1\nkind: Note\nmetadata: {name: obsolete}\nspec: {}\n"
	r.write(t, path, left+middle+removed+right)
	r.write(t, "remove.yaml", "apiVersion: example.org/v1\nkind: Message\nmetadata: {name: gone}\nspec: {}\n---\n")
	r.write(t, "welcome.yaml", "# reserved\n")
	r.write(t, "README.md", "Untouched\n")
	must(t, os.Chmod(filepath.Join(string(r), path), 0700))
	base := r.commit(t)
	r.write(t, path, "a different HEAD\n")
	head := r.commit(t)
	r.write(t, path, "staged\n")
	r.git(t, "add", path)
	r.write(t, path, "unstaged\n")
	objects := r.git(t, "count-objects", "-v")

	s, err := editor.Open(string(r), base)
	must(t, err)
	must(t, s.Patch(id, map[string]any{
		"message":      "Welcome",
		"translations": map[string]any{"de": nil, "fr": "Bonjour"},
		"regions":      []string{"three"},
	}))
	first := diff(t, s)
	if len(first) == 0 || !bytes.Equal(first, diff(t, s)) {
		t.Fatal("unstable initial patch")
	}

	next := editor.ID{APIVersion: id.APIVersion, Kind: id.Kind, Name: "next"}
	must(t, s.Create(next, map[string]any{"message": "New"}, &id))
	must(t, s.Patch(next, map[string]any{"message": "Updated"}))
	other := editor.ID{APIVersion: id.APIVersion, Kind: "Note", Name: id.Name}
	must(t, s.Create(other, map[string]any{}, nil))
	must(t, s.Delete(editor.ID{APIVersion: id.APIVersion, Kind: id.Kind, Name: "gone"}))
	must(t, s.Delete(editor.ID{APIVersion: id.APIVersion, Kind: "Note", Name: "obsolete"}))
	final := diff(t, s)
	if bytes.Contains(first, []byte("Updated")) || !bytes.Equal(final, diff(t, s)) {
		t.Fatal("patches should be independent snapshots")
	}
	if strings.TrimSpace(r.git(t, "rev-parse", "HEAD")) != head || r.git(t, "show", ":"+path) != "staged\n" ||
		r.git(t, "diff", "--name-only") != path+"\n" || r.git(t, "count-objects", "-v") != objects {
		t.Fatal("editor changed source repository")
	}

	// Only the consumer uses Git to apply the standalone patch.
	clone := repo(t.TempDir())
	r.git(t, "clone", "--no-checkout", string(r), string(clone))
	clone.git(t, "read-tree", base)
	clone.write(t, "first.patch", string(first))
	clone.git(t, "apply", "--cached", "--check", "first.patch")
	clone.write(t, "final.patch", string(final))
	clone.git(t, "apply", "--cached", "final.patch")
	if got := clone.git(t, "diff", "--cached", "--name-status", base); got != "D\tremove.yaml\nM\tteam/notes.yml\nA\twelcome-1.yaml\n" {
		t.Fatalf("unexpected paths\n%s", got)
	}
	if !strings.HasPrefix(clone.git(t, "ls-files", "--stage", path), "100755 ") {
		t.Fatal("lost executable mode")
	}
	want := left + `---
apiVersion: example.org/v1
kind: Message
metadata: {name: welcome, labels: {team: west}}
spec:
  message: "Welcome" # greeting
  translations: {nl: Hoi, fr: Bonjour}
  regions: [three]
` + right + `
---
apiVersion: example.org/v1
kind: Message
metadata:
  name: next
spec:
  message: Updated
`
	if got := clone.git(t, "show", ":"+path); got != want {
		t.Fatalf("incorrect stream after applying the patch\n%s", got)
	}
	if got := clone.git(t, "show", ":welcome-1.yaml"); got != "apiVersion: example.org/v1\nkind: Note\nmetadata:\n  name: welcome\nspec: {}\n" {
		t.Fatalf("incorrect creation\n%s", got)
	}
}

func TestSessionReversalsAndFailures(t *testing.T) {
	r := initRepo(t)
	r.write(t, "notes.yaml", welcome+"spec: {message:  'Hello', count: 2} # original")
	base := r.commit(t)
	if _, err := editor.Open(string(r), "HEAD"); err == nil {
		t.Fatal("expected a full commit hash")
	}
	s, err := editor.Open(string(r), base)
	must(t, err)
	must(t, s.Patch(id, map[string]any{"message": "Hello", "missing": nil}))
	if len(diff(t, s)) != 0 {
		t.Fatal("no-op changed formatting")
	}
	must(t, s.Patch(id, map[string]any{"message": "Hi", "new": map[string]any{"flag": true}}))
	saved := diff(t, s)
	wrong := id
	wrong.APIVersion = "example.org/v2"
	for _, err := range []error{
		s.CreateFile(wrong, map[string]any{}, "../escape"),
		s.Create(id, map[string]any{}, nil), s.Patch(wrong, map[string]any{}), s.Delete(wrong),
		s.Patch(id, nil), s.Patch(id, map[string]any{"bad": make(chan string)}),
		s.Create(editor.ID{APIVersion: id.APIVersion, Kind: id.Kind, Name: "../escape"}, map[string]any{}, nil),
	} {
		if err == nil {
			t.Fatal("invalid operation accepted")
		}
	}
	if len(saved) == 0 || !bytes.Equal(saved, diff(t, s)) {
		t.Fatal("failed edits changed the session")
	}
	must(t, s.Patch(id, map[string]any{"message": "Hello", "new": nil}))
	must(t, s.Create(wrong, map[string]any{}, &id))
	must(t, s.Delete(wrong))
	if len(diff(t, s)) != 0 {
		t.Fatal("undo left a formatting change or separator")
	}
	must(t, s.Delete(id))
	must(t, s.Create(id, map[string]any{"message": "Hello", "count": 2}, nil))
	if len(diff(t, s)) != 0 {
		t.Fatal("recreating the same declaration lost its original location or bytes")
	}
}

func TestReadSessionEdits(t *testing.T) {
	r := initRepo(t)
	r.write(t, "messages.yml", `apiVersion: example.org/v1
kind: Message
metadata: {name: welcome, labels: {team: west}}
spec: {translations: {fr: Bonjour, de: Hallo}}
`)
	s, err := editor.Open(string(r), r.commit(t))
	must(t, err)
	original, err := s.Get(id)
	must(t, err)
	must(t, s.Patch(id, map[string]any{"translations": map[string]any{"fr": "Salut", "de": nil}}))
	current, err := s.Get(id)
	must(t, err)
	translations := current.Spec()["translations"].(map[string]any)
	if len(translations) != 1 || translations["fr"] != "Salut" || original.Spec()["translations"].(map[string]any)["fr"] != "Bonjour" {
		t.Fatal("Get did not return independent snapshots of the spec")
	}
	if current["metadata"].(map[string]any)["labels"].(map[string]any)["team"] != "west" {
		t.Fatal("Get lost authored metadata")
	}

	other := id
	other.Name = "hello"
	must(t, s.Create(other, map[string]any{"message": "Hi"}, &id))
	saved := diff(t, s)
	translations["fr"] = "changed outside session"
	items, err := s.List()
	must(t, err)
	if len(items) != 2 || items[0].ID() != other || items[1].ID() != id || items[1].Spec()["translations"].(map[string]any)["fr"] != "Salut" {
		t.Fatal("List did not reflect the created and patched resources")
	}
	items[0].Spec()["message"] = "changed outside session"
	created, err := s.Get(other)
	must(t, err)
	if created.Spec()["message"] != "Hi" || !bytes.Equal(saved, diff(t, s)) {
		t.Fatal("mutating a read result affected the session")
	}

	must(t, s.Delete(id))
	if _, err := s.Get(id); !errors.Is(err, editor.ErrNotFound) {
		t.Fatalf("Get after delete: %v", err)
	}
	items, err = s.List()
	must(t, err)
	if len(items) != 1 || items[0].ID() != other {
		t.Fatal("List included a deleted declaration")
	}
}

func TestRejectInvalidStream(t *testing.T) {
	r := initRepo(t)
	for _, raw := range []string{
		welcome + "spec: {}\n---\n" + welcome + "spec: {}\n",
		welcome + "spec: {key: UNPRINTABLE, key: other}\n",
		welcome + "spec: {key: UNPRINTABLE\n",
		welcome + "spec: &secret {key: UNPRINTABLE}\n",
	} {
		r.write(t, "broken.yaml", raw)
		if _, err := editor.Open(string(r), r.commit(t)); err == nil || strings.Contains(err.Error(), "UNPRINTABLE") {
			t.Fatalf("expected a safe error, got %v", err)
		}
	}
}

func TestPublishRequiresReviewedTip(t *testing.T) {
	r := initRepo(t)
	r.write(t, "message.yaml", welcome+"spec: {message: Hello}\n")
	base := r.commit(t)
	remote := repo(t.TempDir())
	r.git(t, "clone", "--bare", string(r), string(remote))

	edit := func(message string) (*editor.Branch, editor.Review) {
		b, err := editor.OpenBranch(t.Context(), string(remote), "main")
		must(t, err)
		must(t, b.Patch(id, map[string]any{"message": message}))
		review, err := b.Preview()
		must(t, err)
		return b, review
	}
	first, reviewed := edit("First")
	second, stale := edit("Second")
	author := object.Signature{Name: "Test", Email: "test@example.invalid", When: time.Now()}
	hash, err := first.Publish(t.Context(), reviewed, "First", author)
	must(t, err)
	if _, err := second.Publish(t.Context(), stale, "Second", author); err == nil {
		t.Fatal("published over a concurrent update")
	}
	if remote.git(t, "rev-parse", "main", "main^") != hash+"\n"+base+"\n" ||
		!strings.Contains(remote.git(t, "show", "main:message.yaml"), "First") {
		t.Fatal("expected only the first reviewed edit")
	}

	// A normal fast-forward push would silently undo a concurrent rewind.
	third, beforeRewind := edit("Third")
	remote.git(t, "update-ref", "refs/heads/main", base, hash)
	if _, err := third.Publish(t.Context(), beforeRewind, "Third", author); err == nil ||
		remote.git(t, "rev-parse", "main") != base+"\n" {
		t.Fatal("published over a branch rewind")
	}
}
