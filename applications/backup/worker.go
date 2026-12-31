package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"sync/atomic"
	"time"

	"github.com/theking90000/chomage/applications/backup/config"
)

// Only allow known fields into the Pod termination message. Restic diagnostics
// can contain file names, repository URLs and sensitive provider responses.
type report struct {
	Retention      *retentionResult `json:"retention,omitempty"`
	RepositoryID   string           `json:"repositoryID,omitempty"`
	Reason         string           `json:"reason"`
	Snapshot       string           `json:"snapshot,omitempty"`
	BytesProcessed int64            `json:"bytesProcessed"`
	BytesAdded     int64            `json:"bytesAdded,omitempty"`
	FilesProcessed int64            `json:"filesProcessed"`
	Warnings       []string         `json:"warnings,omitempty"`
	ExitCode       int              `json:"exitCode"`
}

var resticID = regexp.MustCompile("^[0-9a-f]{64}$")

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
	var creds map[string]string
	if err != nil || json.Unmarshal(raw, &creds) != nil {
		return report{Reason: "InvalidCredential"}
	}
	env := []string{"RESTIC_REPOSITORY=" + repo, "AWS_EC2_METADATA_DISABLED=true"}
	for _, key := range config.CredentialKeys() {
		if creds[key] != "" {
			env = append(env, key+"="+creds[key])
		} else if !config.Optional(key) {
			return report{Reason: "InvalidCredential"}
		}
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
	cmd := exec.Command("restic", args...)
	cmd.Env = env
	if op == "Backup" {
		cmd.Dir = dir
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return report{Reason: "WorkerError"}
	}
	var diagnostics diagnostics
	cmd.Stderr = &diagnostics
	if cmd.Start() != nil {
		return report{Reason: "WorkerError"}
	}
	r := summary(stdout, op, os.Stdout)
	err = cmd.Wait()
	r.Warnings = diagnostics.warnings()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		r.ExitCode = exit.ExitCode()
		r.Reason = resticReason(r.ExitCode)
	} else if err != nil {
		r.Reason = "WorkerError"
	}
	if len(forget) > 0 && r.Reason == "Completed" && resticID.MatchString(r.Snapshot) {
		r.Retention = runRetention(&r, forget, env)
	}
	if op == "Restore" {
		r.Snapshot = snapshot
	}
	return r
}

// Keep only enough stderr to classify common errors. Never echo a raw line.
type diagnostics []byte

func (d *diagnostics) Write(p []byte) (int, error) {
	*d = append(*d, p[:min(len(p), 8192-len(*d))]...)
	return len(p), nil
}

func (d diagnostics) warnings() []string {
	if len(d) == 0 {
		return nil
	}
	lower := bytes.ToLower(d)
	var warnings []string
	for _, item := range []struct{ pattern, text string }{
		{"permission denied", "Permission denied while accessing data."},
		{"access denied", "Repository access denied. Check bucket permissions."},
		{"no space left", "Insufficient space on disk."},
		{"no such file", "A file was missing during the operation."},
		{"no matching id", "Snapshot not found in this repository."},
		{"no matching snapshot", "Snapshot not found in this repository."},
		{"certificate", "Check the repository TLS certificate."},
		{"timeout", "Repository request timed out."},
		{"no such host", "Repository hostname could not be resolved."},
		{"connection refused", "Repository refused the connection."},
	} {
		if bytes.Contains(lower, []byte(item.pattern)) {
			warnings = append(warnings, item.text)
		}
	}
	if len(warnings) == 0 {
		return []string{"Restic emitted diagnostics. Sensitive details withheld."}
	}
	return warnings
}

// progress contains only numeric observations. Restic status lines may also
// include the names of files currently being processed.
type progress struct {
	Percentage       float64 `json:"percentage"`
	BytesProcessed   int64   `json:"bytesProcessed"`
	BytesTotal       int64   `json:"bytesTotal,omitempty"`
	FilesProcessed   int64   `json:"filesProcessed"`
	FilesTotal       int64   `json:"filesTotal,omitempty"`
	RemainingSeconds int64   `json:"remainingSeconds,omitempty"`
	Errors           int64   `json:"errorCount,omitempty"`
}

// Sample independently of the Restic stream, including during quiet periods.
func logProgress(out io.Writer, op string, latest *atomic.Pointer[progress], stop <-chan struct{}) {
	start := time.Now()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	enc := json.NewEncoder(out)
	for {
		select {
		case <-stop:
			return
		case now := <-ticker.C:
			event := struct {
				Event     string `json:"event"`
				Operation string `json:"operation"`
				Elapsed   int64  `json:"elapsedSeconds"`
				*progress
			}{"progress", op, int64(now.Sub(start) / time.Second), latest.Load()}
			if enc.Encode(event) != nil {
				return
			}
		}
	}
}

func summary(reader io.Reader, op string, out io.Writer) report {
	if op == "BackupRepository" {
		var cfg struct {
			ID string `json:"id"`
		}
		err := json.NewDecoder(reader).Decode(&cfg)
		io.Copy(io.Discard, reader)
		if err != nil || !resticID.MatchString(cfg.ID) {
			return report{Reason: "InvalidRepositoryID"}
		}
		return report{Reason: "Completed", RepositoryID: cfg.ID}
	}
	var latest atomic.Pointer[progress]
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		logProgress(out, op, &latest, stop)
	}()
	defer func() { close(stop); <-done }()
	r := report{Reason: "MissingSummary"}
	scan := bufio.NewScanner(reader)
	scan.Buffer(nil, 1<<20)
	for scan.Scan() {
		var m struct {
			Type       string  `json:"message_type"`
			Snapshot   string  `json:"snapshot_id"`
			Bytes      int64   `json:"total_bytes_processed"`
			Files      int64   `json:"total_files_processed"`
			Added      int64   `json:"data_added_packed"`
			Restored   int64   `json:"bytes_restored"`
			Count      int64   `json:"files_restored"`
			Skipped    int64   `json:"files_skipped"`
			Percent    float64 `json:"percent_done"`
			BytesDone  int64   `json:"bytes_done"`
			FilesDone  int64   `json:"files_done"`
			TotalBytes int64   `json:"total_bytes"`
			TotalFiles int64   `json:"total_files"`
			Remaining  int64   `json:"seconds_remaining"`
			Errors     int64   `json:"error_count"`
		}
		if json.Unmarshal(scan.Bytes(), &m) != nil {
			continue
		}
		if m.Type == "status" {
			if op == "Restore" {
				m.BytesDone, m.FilesDone = m.Restored, m.Count
			}
			latest.Store(&progress{
				Percentage: m.Percent * 100, BytesProcessed: m.BytesDone, BytesTotal: m.TotalBytes,
				FilesProcessed: m.FilesDone, FilesTotal: m.TotalFiles, RemainingSeconds: m.Remaining, Errors: m.Errors,
			})
			continue
		}
		if m.Type != "summary" {
			continue
		}
		if op == "Backup" && resticID.MatchString(m.Snapshot) {
			r = report{Reason: "Completed", Snapshot: m.Snapshot, BytesProcessed: m.Bytes, FilesProcessed: m.Files, BytesAdded: m.Added}
		} else if op == "Restore" {
			r = report{Reason: "Completed", BytesProcessed: m.Restored, FilesProcessed: m.Count}
			if m.Skipped > 0 {
				r.Reason = "FilesSkipped"
			}
		}
	}
	if scan.Err() != nil {
		io.Copy(io.Discard, reader)
		r.Reason = "InvalidSummary"
	}
	return r
}

func resticReason(code int) string {
	reason := map[int]string{3: "IncompleteSnapshot", 10: "RepositoryNotFound", 11: "RepositoryLocked", 12: "InvalidPassword", 130: "Interrupted"}[code]
	if reason == "" {
		return "ResticFailed"
	}
	return reason
}
