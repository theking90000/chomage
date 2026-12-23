package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/theking90000/chomage/applications/dns/operator/plan"
)

func TestCredentialChangeStopsWrite(t *testing.T) {
	w := writer{directory: t.TempDir()}
	for _, name := range []string{"opaque-../other", "opaque-missing", "not-approved"} {
		if _, err := w.credential(name); err != errKey {
			t.Fatal("unapproved credential")
		}
	}
	if err := os.WriteFile(filepath.Join(w.directory, "opaque-test"), []byte(t.Name()), 0600); err != nil {
		t.Fatal(err)
	}
	if err := w.publish(t.Context(), "opaque-test", observation{}, plan.Key{}, nil, nil); err != errKey {
		t.Fatal("stale authorization")
	}
}
