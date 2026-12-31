package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

type backupOptions struct {
	Tags             []string                   `json:"tags"`
	Exclude          []string                   `json:"exclude"`
	ExcludeIfPresent []string                   `json:"excludeIfPresent"`
	ExcludeCaches    bool                       `json:"excludeCaches"`
	Retention        map[string]json.RawMessage `json:"retention"`
}

type retentionResult struct {
	Phase    string `json:"phase"`
	Reason   string `json:"reason"`
	ExitCode *int   `json:"exitCode,omitempty"`
}

const retentionTag = "chomage-retained-complete"

var tagName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,62}$`)
var withinDuration = regexp.MustCompile(`^([1-9][0-9]{0,3}y)?([1-9][0-9]{0,3}m)?([1-9][0-9]{0,3}d)?([1-9][0-9]{0,3}h)?$`)

// Build both argument lists before starting the backup. A single --tag
// with comma-separated values requires both tags to match in Restic.
func backupArgs(volume, uid, raw string) (args, forget []string, ok bool) {
	var opts backupOptions
	if raw != "" && json.Unmarshal([]byte(raw), &opts) != nil {
		return nil, nil, false
	}
	tag := "chomage-volume=" + volume
	args = []string{"backup", "--force", "--host", volume, "--tag", tag, "--tag", "backup-" + uid}
	for _, t := range opts.Tags {
		if !tagName.MatchString(t) || strings.HasPrefix(t, "backup-") || strings.HasPrefix(t, "chomage-") {
			return nil, nil, false
		}
		args = append(args, "--tag", t)
	}
	for _, pattern := range opts.Exclude {
		args = append(args, "--exclude", pattern)
	}
	for _, marker := range opts.ExcludeIfPresent {
		args = append(args, "--exclude-if-present", marker)
	}
	if opts.ExcludeCaches {
		args = append(args, "--exclude-caches")
	}
	if opts.Retention != nil {
		if len(opts.Retention) == 0 || uid == "" {
			return nil, nil, false
		}
		forget = []string{"--no-cache", "forget", "--host", volume, "--tag", tag + "," + retentionTag, "--keep-tag", "backup-" + uid}
		for _, key := range []string{"last", "hourly", "daily", "weekly", "monthly", "yearly", "within"} {
			v, found := opts.Retention[key]
			if !found {
				continue
			}
			var value string
			if key == "within" {
				if json.Unmarshal(v, &value) != nil || value == "" || !withinDuration.MatchString(value) {
					return nil, nil, false
				}
			} else {
				var n int32
				if json.Unmarshal(v, &n) != nil || n < 1 {
					return nil, nil, false
				}
				value = strconv.Itoa(int(n))
			}
			forget = append(forget, "--keep-"+key, value)
			delete(opts.Retention, key)
		}
		if len(opts.Retention) != 0 {
			return nil, nil, false
		}
	}
	return append(args, "."), forget, true
}

// Restic may save an incomplete snapshot on exit 3. Enroll only after
// success. Tagging rewrites the snapshot, so publish its replacement ID.
func runRetention(r *report, args, env []string) *retentionResult {
	tag := exec.Command("restic", "--no-cache", "--json", "tag", "--add", retentionTag, r.Snapshot)
	tag.Env = env
	data, err := tag.Output()
	type tagEvent struct {
		Type string `json:"message_type"`
		Old  string `json:"old_snapshot_id"`
		New  string `json:"new_snapshot_id"`
	}
	// Restic 0.18.1 may print a lock notice before the JSON events.
	lines := bufio.NewScanner(bytes.NewReader(data))
	valid := false
	for lines.Scan() {
		var change tagEvent
		if json.Unmarshal(lines.Bytes(), &change) == nil && change.Type == "changed" && change.Old == r.Snapshot && resticID.MatchString(change.New) && change.New != change.Old {
			r.Snapshot = change.New
			valid = true
			break
		}

	}
	if err != nil {
		return retentionFailure(err)
	}
	if !valid {
		return &retentionResult{Phase: "Failed", Reason: "InvalidTagReport"}
	}

	cmd := exec.Command("restic", args...)
	cmd.Env = env
	if err := cmd.Run(); err != nil {
		return retentionFailure(err)
	}
	return &retentionResult{Phase: "Succeeded", Reason: "Completed", ExitCode: new(0)}
}

func retentionFailure(err error) *retentionResult {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return &retentionResult{Phase: "Failed", Reason: "WorkerError"}
	}
	code := exit.ExitCode()
	return &retentionResult{Phase: "Failed", Reason: resticReason(code), ExitCode: &code}
}
