package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackupOptions(t *testing.T) {
	for _, raw := range []string{`{"tags":["chomage-retained"]}`, `{"tags":["backup-id"]}`, `{"tags":["a,chomage-retained"]}`, `{"retention":{}}`, `{"retention":{"last":0}}`, `{"retention":{"within":"0h"}}`, `{"retention":{"unknown":1}}`} {
		if _, _, ok := backupArgs("ns/claim", "id", raw); ok {
			t.Errorf("accepted %s", raw)
		}
	}
	args, forget, ok := backupArgs("ns/claim", "id", `{"tags":["custom"],"exclude":["*.tmp"],"excludeCaches":true,"excludeIfPresent":[".skip"],"retention":{"last":1,"hourly":2,"daily":3,"weekly":4,"monthly":5,"yearly":6,"within":"1y2m3d4h"}}`)
	if !ok || !strings.Contains(strings.Join(args, " "), "--tag custom --exclude *.tmp --exclude-if-present .skip --exclude-caches") || !strings.HasSuffix(strings.Join(forget, " "), "--keep-last 1 --keep-hourly 2 --keep-daily 3 --keep-weekly 4 --keep-monthly 5 --keep-yearly 6 --keep-within 1y2m3d4h") {
		t.Fatal(args, forget)
	}
}

func TestRetentionFailure(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("BACKUP_VOLUME", "ns/claim")
	t.Setenv("BACKUP_OPTIONS", `{"retention":{"daily":2}}`)
	script := `#!/bin/sh
if [ "$2" = forget ]; then exit 11; fi
echo '{"message_type":"summary","snapshot_id":"` + strings.Repeat("a", 64) + `"}'
`
	if err := os.WriteFile(filepath.Join(dir, "restic"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	r := execute("Backup", "", "id", dir, nil)
	if r.Reason != "Completed" || r.Retention == nil || r.Retention.Phase != "Failed" || r.Retention.Reason != "RepositoryLocked" || *r.Retention.ExitCode != 11 {
		t.Fatal(r, r.Retention)
	}
}

func TestResticRetentionScope(t *testing.T) {
	if _, err := exec.LookPath("restic"); err != nil {
		t.Skip("requires Restic")
	}
	env := []string{"RESTIC_REPOSITORY=" + t.TempDir(), "RESTIC_PASSWORD=testing"}
	if r := verifyRepository(env, true, ""); r.Reason != "Completed" {
		t.Fatal(r)
	}
	dir := t.TempDir()
	for _, file := range []string{"keep", "skip.tmp"} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(file), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(volume, id, opts string) string {
		t.Setenv("BACKUP_VOLUME", volume)
		t.Setenv("BACKUP_OPTIONS", opts)
		r := execute("Backup", "", id, dir, env)
		if r.Reason != "Completed" || (opts != "" && (r.FilesProcessed != 1 || r.Retention == nil || r.Retention.Phase != "Succeeded")) {
			t.Fatal(r, r.Retention)
		}
		return r.Snapshot
	}
	const opts = `{"exclude":["*.tmp"],"retention":{"last":1}}`
	manual := run("ns/claim", "manual", "")
	other := run("other/claim", "other", opts)
	run("ns/claim", "old", opts)
	current := run("ns/claim", "new", opts)
	cmd := exec.Command("restic", "--no-cache", "snapshots", "--json")
	cmd.Env = env
	data, err := cmd.Output()
	var snapshots []struct{ ID string }
	if err != nil || json.Unmarshal(data, &snapshots) != nil {
		t.Fatal(err, string(data))
	}
	want := map[string]bool{manual: true, other: true, current: true}
	for _, s := range snapshots {
		if !want[s.ID] {
			t.Fatal("unexpected snapshot", s.ID)
		}
		delete(want, s.ID)
	}
	if len(want) != 0 {
		t.Fatal("missing snapshots", want)
	}
}
