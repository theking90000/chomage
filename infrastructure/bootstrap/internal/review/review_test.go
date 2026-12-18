package review

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
)

type shortWriter struct{}

func (shortWriter) Write(b []byte) (int, error) { return len(b) - 1, nil }

func TestReviewRendersAllChangesBeforeReading(t *testing.T) {
	patch := []byte("diff --git a/a b/a\n-a\n+b\n")
	for _, input := range []string{"", "n", "yes", "Y", "authorize my-cluster"} {
		var out bytes.Buffer
		err := Git(t.Context(), &out, func(context.Context) (string, error) {
			if out.String() != string(patch)+"Commit? [y/N] " {
				t.Fatal("incorrect review")
			}
			return input, nil
		}, patch, "Commit?")
		if (input == "yes" || input == "Y") != (err == nil) {
			t.Fatalf("incorrect decision for %q", input)
		}
	}
	fail := func(context.Context) (string, error) { t.Fatal("read an incomplete patch"); return "", nil }
	if !errors.Is(Git(t.Context(), shortWriter{}, fail, patch, "Commit?"), io.ErrShortWrite) || Git(t.Context(), io.Discard, fail, nil, "Commit?") == nil {
		t.Fatal("accepted an incomplete review")
	}
}
