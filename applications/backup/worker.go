package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"

	"github.com/theking90000/chomage/applications/backup/config"
	"github.com/theking90000/chomage/applications/backup/restic"
)

type report = restic.Report
type retentionResult = restic.RetentionResult

var resticID = restic.ID

func worker() int {
	r := runWorker()
	data, _ := json.Marshal(r)
	if os.WriteFile("/dev/termination-log", data, 0600) != nil || r.Reason != "Completed" {
		return 1
	}
	return 0
}

func runWorker() report {
	if os.Getenv("OPERATION") == "Backup" {
		if uid := os.Getenv("POD_UID"); uid == "" || uid != os.Getenv("APPROVED_POD_UID") {
			return report{Reason: "SourceChanged"}
		}
	}
	repo := os.Getenv("REPOSITORY")
	if !config.ValidEndpoint(repo) {
		return report{Reason: "InvalidRepository"}
	}
	raw, err := os.ReadFile("/credentials/repository")
	if err != nil {
		return report{Reason: "InvalidCredential"}
	}
	env, err := restic.Environment(repo, raw)
	if err != nil {
		return report{Reason: "InvalidCredential"}
	}
	probe := os.Getenv("OPERATION") == "BackupRepository"
	expected := os.Getenv("EXPECTED_REPOSITORY_ID")
	if probe || expected != "" {
		check := verifyRepository(env, probe && os.Getenv("INITIALIZE") == "true", expected)
		if probe || check.Reason != "Completed" {
			return check
		}
	}
	return execute(os.Getenv("OPERATION"), os.Getenv("SNAPSHOT"), os.Getenv("REQUEST_UID"), "/data", env)
}

func verifyRepository(env []string, initialize bool, expected string) report {
	check := execute("BackupRepository", "", "", "", env)
	if expected != "" {
		if check.ExitCode == 10 {
			check.Reason = "RepositoryLost"
		}
		if check.Reason == "Completed" && check.RepositoryID != expected {
			check.Reason = "RepositoryMismatch"
		}
		return check
	}
	// Restic exit code 10 is the only signal that permits initialization.
	if !initialize || check.ExitCode != 10 {
		return check
	}
	cmd := exec.Command("restic", "--json", "--no-cache", "init")
	cmd.Env = env
	// Discard all output. Only a fresh check can establish readiness.
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return report{Reason: "WorkerError"}
		}
		return report{Reason: "InitializationFailed", ExitCode: exit.ExitCode()}
	}
	return execute("BackupRepository", "", "", "", env)
}

func execute(op, snapshot, uid, dir string, env []string) report {
	args := []string{"--json", "--no-cache"}
	var forget []string
	switch op {
	case "BackupRepository":
		args = append(args, "cat", "config")
	case "Backup":
		volume := os.Getenv("BACKUP_VOLUME")
		if volume == "" {
			return report{Reason: "MissingVolumeIdentity"}
		}
		backup, retention, ok := backupArgs(volume, uid, os.Getenv("BACKUP_OPTIONS"))
		if !ok {
			return report{Reason: "InvalidBackupOptions"}
		}
		args = append(args, backup...)
		forget = retention
	case "Restore":
		if !resticID.MatchString(snapshot) {
			return report{Reason: "InvalidSnapshot"}
		}
		f, err := os.Open(dir)
		if err != nil {
			return report{Reason: "DestinationUnavailable"}
		}
		_, err = f.Readdirnames(1)
		f.Close()
		if err == nil {
			return report{Reason: "DestinationNotEmpty"}
		}
		if err != io.EOF {
			return report{Reason: "DestinationUnavailable"}
		}
		args = append(args, "restore", snapshot, "--target", dir, "--overwrite", "never", "--verify")
	default:
		return report{Reason: "InvalidOperation"}
	}
	r := restic.Run(context.Background(), op, dir, env, args, os.Stdout)
	if len(forget) > 0 && r.Reason == "Completed" && resticID.MatchString(r.Snapshot) {
		r.Retention = runRetention(&r, forget, env)
	}
	if op == "Restore" {
		r.Snapshot = snapshot
	}
	return r
}
