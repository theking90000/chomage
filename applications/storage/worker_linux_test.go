package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDirectory(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	d, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	fd := int(d.Fd())
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "..", "/absolute", "../unsafe", "a/../b", "link/escape", "a//b", "link"} {
		if err := makeDirectory(fd, bad, true); err == nil {
			t.Fatalf("allowed %q", bad)
		}
	}
	if err := makeDirectory(fd, "a/b", true); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "a/b/keep")
	if err := os.WriteFile(file, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := makeDirectory(fd, "a/b", true); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "existing" {
		t.Fatal("data changed")
	}
	if err := makeDirectory(fd, "a/b/keep", true); err == nil {
		t.Fatal("adopted file")
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatal("escaped")
	}
}

func TestPrepareRequiresExistingRoot(t *testing.T) {
	root := t.TempDir()
	if err := prepare(filepath.Join(root, "missing"), "nested", true); err == nil {
		t.Fatal("created a missing pool root")
	}
	if err := prepare(root, "verified/nested", false); err == nil {
		t.Fatal("created missing existingPath")
	}
	if err := prepare(root, "verified/nested", true); err != nil {
		t.Fatal(err)
	}
	if err := prepare(root, "verified/nested", false); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(filepath.Join(root, "verified/nested")); err != nil || !st.IsDir() {
		t.Fatal("directory missing", err)
	}
}
