package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/backup/config"
)

func TestResticRoundTrip(t *testing.T) {
	t.Setenv("BACKUP_VOLUME", "photos/library-disk")
	if _, err := exec.LookPath("restic"); err != nil {
		t.Skip("install restic to run the filesystem integration test")
	}
	src, dst := t.TempDir(), t.TempDir()
	env := []string{"RESTIC_REPOSITORY=" + t.TempDir(), "RESTIC_PASSWORD=testing"}
	if r := verifyRepository(env, false, ""); r.Reason != "RepositoryNotFound" || r.ExitCode != 10 {
		t.Fatal(r)
	}
	initial := verifyRepository(env, true, "")
	if initial.Reason != "Completed" || !resticID.MatchString(initial.RepositoryID) {
		t.Fatal(initial)
	}
	missing := t.TempDir()
	if r := verifyRepository([]string{"RESTIC_REPOSITORY=" + missing, env[1]}, true, initial.RepositoryID); r.Reason != "RepositoryLost" {
		t.Fatal(r)
	}
	if _, err := os.Stat(filepath.Join(missing, "config")); !os.IsNotExist(err) {
		t.Fatal("missing repository recreated")
	}
	if r := verifyRepository(env, true, testID); r.Reason != "RepositoryMismatch" {
		t.Fatal(r)
	}
	if err := os.WriteFile(filepath.Join(src, "hello"), []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	if r := verifyRepository(env, true, ""); r.Reason != "Completed" {
		t.Fatal(r)
	}
	b := execute("Backup", "", "uid", src, env)
	if b.Reason != "Completed" || b.BytesProcessed != 5 || b.BytesAdded < 1 || b.FilesProcessed != 1 || !resticID.MatchString(b.Snapshot) || len(b.Warnings) > 0 {
		t.Fatal(b)
	}
	// A newer snapshot at the same path for another claim must not become the parent.
	t.Setenv("BACKUP_VOLUME", "photos/other")
	if other := execute("Backup", "", "other", src, env); other.Reason != "Completed" {
		t.Fatal(other)
	}
	t.Setenv("BACKUP_VOLUME", "photos/library-disk")
	next := execute("Backup", "", "repeat", src, env)
	if next.Reason != "Completed" || !resticID.MatchString(next.Snapshot) {
		t.Fatal(next)
	}
	cmd := exec.Command("restic", "--no-cache", "cat", "snapshot", next.Snapshot)
	cmd.Env = env
	data, err := cmd.Output()
	var snapshot struct {
		Parent   string
		Hostname string
		Tags     []string
	}
	if err != nil || json.Unmarshal(data, &snapshot) != nil || snapshot.Parent != b.Snapshot || snapshot.Hostname != "photos/library-disk" || !slices.Contains(snapshot.Tags, "chomage-volume=photos/library-disk") || !slices.Contains(snapshot.Tags, "backup-repeat") {
		t.Fatalf("snapshot metadata %s, error %v", data, err)
	}
	r := execute("Restore", next.Snapshot, "", dst, env)
	if r.Reason != "Completed" || r.BytesProcessed != 5 || r.FilesProcessed != 1 {
		t.Fatal(r)
	}
	if data, err := os.ReadFile(filepath.Join(dst, "hello")); err != nil || string(data) != "hello" {
		t.Fatalf("%v: %s", err, data)
	}
	if r := execute("Restore", next.Snapshot, "", dst, env); r.Reason != "DestinationNotEmpty" {
		t.Fatal(r)
	}
	env[1] = "RESTIC_PASSWORD=wrong"
	if r := verifyRepository(env, true, ""); r.Reason != "InvalidPassword" || r.ExitCode != 12 {
		t.Fatal(r)
	}
}

func TestIncompleteSnapshot(t *testing.T) {
	t.Setenv("BACKUP_OPTIONS", `{"retention":{"last":1}}`)
	t.Setenv("BACKUP_VOLUME", "photos/library-disk")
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
	if r.Retention != nil || r.Reason != "IncompleteSnapshot" || r.BytesProcessed != 12 || r.ExitCode != 3 || len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "Permission denied") || strings.Contains(r.Warnings[0], "private") {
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

func TestRepositoryInitializationGuard(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	// Simulate Restic responses and record the actual sequence of subcommands.
	script := `#!/bin/sh
echo "$3" >> "$TRACE"
case "$3" in
 cat)
  echo '{"id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}'
  if [ -e "$TRACE.initialized" ]; then exit "$RECHECK"; fi
  exit "$CHECK" ;;
 init)
  : > "$TRACE.initialized"
  exit "$INIT" ;;
 *) exit 99 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "restic"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                                string
		enabled                             bool
		check, init, recheck, reason, trace string
	}{
		{"disabled", false, "10", "0", "0", "RepositoryNotFound", "cat"},
		{"exists", true, "0", "0", "0", "Completed", "cat"},
		{"permission or network failure", true, "1", "0", "0", "ResticFailed", "cat"},
		{"locked", true, "11", "0", "0", "RepositoryLocked", "cat"},
		{"bad password", true, "12", "0", "0", "InvalidPassword", "cat"},
		{"initialize", true, "10", "0", "0", "Completed", "cat init cat"},
		{"write failure", true, "10", "1", "0", "InitializationFailed", "cat init"},
		{"verify failed", true, "10", "0", "12", "InvalidPassword", "cat init cat"},
		{"still missing", true, "10", "0", "10", "RepositoryNotFound", "cat init cat"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trace := filepath.Join(t.TempDir(), "trace")
			r := verifyRepository([]string{"TRACE=" + trace, "CHECK=" + tc.check, "INIT=" + tc.init, "RECHECK=" + tc.recheck}, tc.enabled, "")
			got, err := os.ReadFile(trace)
			if err != nil || strings.Join(strings.Fields(string(got)), " ") != tc.trace || r.Reason != tc.reason {
				t.Fatalf("trace %q, report %+v, error %v", got, r, err)
			}
		})
	}
}
