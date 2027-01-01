// Package restic runs the same bounded, redacted transfer protocol for
// Backup Jobs and node-local CSI transfers.
package restic

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"regexp"
	"sync/atomic"
	"time"

	"github.com/theking90000/chomage/applications/backup/config"
)

type RetentionResult struct {
	Phase    string `json:"phase"`
	Reason   string `json:"reason"`
	ExitCode *int   `json:"exitCode,omitempty"`
}

// Only allow known fields into the Pod termination message. Restic diagnostics
// can contain file names, repository URLs and sensitive provider responses.
type Report struct {
	Retention      *RetentionResult `json:"retention,omitempty"`
	RepositoryID   string           `json:"repositoryID,omitempty"`
	Reason         string           `json:"reason"`
	Snapshot       string           `json:"snapshot,omitempty"`
	BytesProcessed int64            `json:"bytesProcessed"`
	BytesAdded     int64            `json:"bytesAdded,omitempty"`
	FilesProcessed int64            `json:"filesProcessed"`
	Warnings       []string         `json:"warnings,omitempty"`
	ExitCode       int              `json:"exitCode"`
}

var ID = regexp.MustCompile("^[0-9a-f]{64}$")

// Run streams progress without collecting raw provider output.
func Run(ctx context.Context, op, dir string, env, args []string, out io.Writer) Report {
	cmd := exec.CommandContext(ctx, "restic", args...)
	cmd.Env = env
	if op == "Backup" {
		cmd.Dir = dir
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Report{Reason: "WorkerError"}
	}
	var diagnostics diagnostics
	cmd.Stderr = &diagnostics
	if cmd.Start() != nil {
		return Report{Reason: "WorkerError"}
	}
	r := Summary(stdout, op, out)
	err = cmd.Wait()
	r.Warnings = diagnostics.warnings()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		r.ExitCode = exit.ExitCode()
		r.Reason = Reason(r.ExitCode)
	} else if err != nil {
		r.Reason = "WorkerError"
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

func Summary(reader io.Reader, op string, out io.Writer) Report {
	if op == "BackupRepository" {
		var cfg struct {
			ID string `json:"id"`
		}
		err := json.NewDecoder(reader).Decode(&cfg)
		io.Copy(io.Discard, reader)
		if err != nil || !ID.MatchString(cfg.ID) {
			return Report{Reason: "InvalidRepositoryID"}
		}
		return Report{Reason: "Completed", RepositoryID: cfg.ID}
	}
	var latest atomic.Pointer[progress]
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		logProgress(out, op, &latest, stop)
	}()
	defer func() { close(stop); <-done }()
	r := Report{Reason: "MissingSummary"}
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
		if op == "Backup" && ID.MatchString(m.Snapshot) {
			r = Report{Reason: "Completed", Snapshot: m.Snapshot, BytesProcessed: m.Bytes, FilesProcessed: m.Files, BytesAdded: m.Added}
		} else if op == "Restore" {
			r = Report{Reason: "Completed", BytesProcessed: m.Restored, FilesProcessed: m.Count}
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

func Reason(code int) string {
	reason := map[int]string{3: "IncompleteSnapshot", 10: "RepositoryNotFound", 11: "RepositoryLocked", 12: "InvalidPassword", 130: "Interrupted"}[code]
	if reason == "" {
		return "ResticFailed"
	}
	return reason
}

// Environment constructs the same allowlisted credentials for every executor.
func Environment(url string, raw []byte) ([]string, error) {
	var creds map[string]string
	if !config.ValidEndpoint(url) || json.Unmarshal(raw, &creds) != nil {
		return nil, errors.New("invalid repository input")
	}
	env := []string{"RESTIC_REPOSITORY=" + url, "AWS_EC2_METADATA_DISABLED=true"}
	for _, key := range config.CredentialKeys() {
		if creds[key] != "" {
			env = append(env, key+"="+creds[key])
		} else if !config.Optional(key) {
			return nil, errors.New("missing repository credential")
		}
	}
	return env, nil
}
