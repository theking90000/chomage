package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/backup/config"
)

func TestResticRoundTrip(t *testing.T) {
	if _, err := exec.LookPath("restic"); err != nil {
		t.Skip("install restic to run the filesystem integration test")
	}
	src, dst := t.TempDir(), t.TempDir()
	env := []string{"RESTIC_REPOSITORY=" + t.TempDir(), "RESTIC_PASSWORD=testing"}
	init := exec.Command("restic", "init")
	init.Env = env
	if out, err := init.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(src, "hello"), []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	if r := execute("BackupRepository", "", "", "", env); r.Reason != "Completed" {
		t.Fatal(r)
	}
	b := execute("Backup", "", "uid", src, env)
	if b.Reason != "Completed" || b.BytesProcessed != 5 || b.BytesAdded < 1 || b.FilesProcessed != 1 || !snapshotID.MatchString(b.Snapshot) || len(b.Warnings) > 0 {
		t.Fatal(b)
	}
	r := execute("Restore", b.Snapshot, "", dst, env)
	if r.Reason != "Completed" || r.BytesProcessed != 5 || r.FilesProcessed != 1 {
		t.Fatal(r)
	}
	if data, err := os.ReadFile(filepath.Join(dst, "hello")); err != nil || string(data) != "hello" {
		t.Fatalf("%v: %s", err, data)
	}
	if r := execute("Restore", b.Snapshot, "", dst, env); r.Reason != "DestinationNotEmpty" {
		t.Fatal(r)
	}
	env[1] = "RESTIC_PASSWORD=wrong"
	if r := execute("BackupRepository", "", "", "", env); r.Reason != "InvalidPassword" || r.ExitCode != 12 {
		t.Fatal(r)
	}
}

func TestIncompleteSnapshot(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	script := `#!/bin/sh
echo '{"message_type":"summary","snapshot_id":"` + strings.Repeat("a", 64) + `","total_bytes_processed":12}'
echo "permission denied: private-file-name" >&2
exit 3
`
	if err := os.WriteFile(filepath.Join(dir, "restic"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	r := execute("Backup", "", "uid", dir, nil)
	if r.Reason != "IncompleteSnapshot" || r.BytesProcessed != 12 || r.ExitCode != 3 || len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "Permission denied") || strings.Contains(r.Warnings[0], "private") {
		t.Fatal(r)
	}
}

func TestRepositoryURL(t *testing.T) {
	for _, s := range []string{"s3:https://example.org", "s3:http://example.org/b", "s3:https://x:y@example.org/b", "rest:foo", "local:/data"} {
		if config.ValidEndpoint(s) {
			t.Fatal(s)
		}
	}
	if !config.ValidEndpoint("s3:https://example.org/bucket/photos") {
		t.Fatal("valid URL rejected")
	}
}
