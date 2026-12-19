package gitaccess

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRevisionRevalidation(t *testing.T) {
	repo, c := local(t)
	head := repo.Revision()
	s := repo.Source(c, func(context.Context) (string, error) { return head, nil })
	ctx := t.Context()
	if err := s.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	for _, changed := range []string{"", strings.Repeat("a", 40)} {
		head = changed
		if err := s.Clean(ctx); err != nil {
			t.Fatal(err)
		}
		if !errors.Is(s.Verify(ctx), ErrRevision) {
			t.Fatal("accepted changed or missing remote main")
		}
	}
	head = s.Revision()
	if err := os.WriteFile(filepath.Join(s.Directory(), "README.md"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if s.Clean(ctx) == nil || s.Verify(ctx) == nil {
		t.Fatal("accepted local changes")
	}
}
