package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const requestedAt = group + "/requestedAt"

func newBackup(p *object, spec fields, due time.Time, token string) *object {
	// Use stable names so a lost create response can be retried safely.
	name := fmt.Sprintf("backup-%s-%s", p.GetUID(), due.Format("20060102-1504"))
	annotations := map[string]string{scheduledAt: due.Format(time.RFC3339)}
	if token != "" {
		// A manual retry can happen in another minute.
		id := sha256.Sum256([]byte(string(p.GetUID()) + "/" + token))
		name = fmt.Sprintf("manual-%x", id[:16])
		annotations[requestedAt] = token
	}
	request := maps.Clone(spec)
	for _, key := range []string{"schedule", "timeZone", "suspend", "historyLimit"} {
		delete(request, key)
	}
	b := &object{Object: fields{"apiVersion": group + "/v1", "kind": "Backup", "spec": request}}
	b.SetNamespace(p.GetNamespace())
	b.SetName(name)
	b.SetAnnotations(annotations)
	b.SetOwnerReferences([]meta.OwnerReference{{APIVersion: group + "/v1", Kind: "BackupPolicy", Name: p.GetName(), UID: p.GetUID(), Controller: new(true)}})
	return b
}

func (s scheduler) sync(ctx context.Context, p *object, runs []*object, now time.Time) (bool, error) {
	spec := p.Object["spec"].(fields)
	old, _ := p.Object["status"].(fields)
	ns := p.GetNamespace()
	sourceNS, _ := spec["sourceNamespace"].(string)
	if sourceNS == "" {
		sourceNS = ns
	}
	status := fields{"observedGeneration": p.GetGeneration(), "source": sourceNS + "/" + spec["source"].(string), "phase": "Scheduled"}
	limit, ok := spec["historyLimit"].(int64)
	if !ok {
		limit = 10
	}
	token := p.GetAnnotations()[requestedAt]
	handled, _ := old["lastHandledRequestAt"].(string)
	last, _ := old["lastScheduleTime"].(string)
	success, _ := old["lastSuccessfulTime"].(string)
	api := s.client.Resource(backups).Namespace(ns)
	due, next, reason := occurrences(p, spec, old, now)
	var lastCompletion string
	var history []any
	var expired []*object
	slices.SortFunc(runs, func(a, b *object) int {
		return strings.Compare(b.GetAnnotations()[scheduledAt], a.GetAnnotations()[scheduledAt])
	})
	for _, b := range runs {
		at := b.GetAnnotations()[scheduledAt]
		if b.GetNamespace() != ns || at == "" {
			continue
		}
		if request := b.GetAnnotations()[requestedAt]; request == "" {
			last = max(last, at)
		} else if request == token {
			// Recover a successful create even if the status write was interrupted.
			handled = request
		}
		state, _ := b.Object["status"].(fields)
		if state["phase"] != "Succeeded" && state["phase"] != "Failed" {
			status["activeBackup"] = b.GetName()
			continue
		}
		completed, _ := state["completedAt"].(string)
		lastCompletion = max(lastCompletion, completed)
		if state["phase"] == "Succeeded" {
			success = max(success, completed)
		}
		if int64(len(history)) < limit {
			entry := fields{"name": b.GetName(), "scheduledAt": at}
			for _, key := range []string{"phase", "reason", "completedAt", "durationSeconds", "bytesProcessed", "bytesAdded", "snapshot"} {
				if v, ok := state[key]; ok {
					entry[key] = v
				}
			}
			history = append(history, entry)
		} else if b.GetDeletionTimestamp() == nil && (state["jobName"] == nil || state["cleanup"] == "Complete") {
			expired = append(expired, b)
		}
	}
	if len(history) > 0 {
		status["history"] = history
	}
	if success != "" {
		status["lastSuccessfulTime"] = success
	}
	if !next.IsZero() {
		status["nextScheduleTime"] = next.Format(time.RFC3339)
	}
	manual := token != "" && token != handled
	switch {
	case reason != "":
		status["phase"] = "Invalid"
		status["reason"] = reason
	case spec["suspend"] == true:
		status["phase"] = "Suspended"
	case status["activeBackup"] != nil:
		status["phase"] = "Running"
	// A previous run may have completed while the scheduler was offline.
	case manual || (!due.IsZero() && due.Format(time.RFC3339) > max(last, lastCompletion)):
		if manual {
			due = now
			handled = token
		} else {
			token = ""
			last = due.Format(time.RFC3339)
		}
		b := newBackup(p, spec, due, token)
		if _, err := api.Create(ctx, b, meta.CreateOptions{}); err != nil {
			return false, err
		}
		status["phase"] = "Running"
		status["activeBackup"] = b.GetName()
	}
	if handled != "" {
		status["lastHandledRequestAt"] = handled
	}
	if last != "" {
		status["lastScheduleTime"] = last
	}
	changed := !reflect.DeepEqual(old, status)
	if changed {
		p.Object["status"] = status
		saved, err := s.client.Resource(policies).Namespace(ns).UpdateStatus(ctx, p, meta.UpdateOptions{})
		if err != nil {
			return false, err
		}
		// An old CRD prunes the acknowledgement. Keep the Backup as evidence
		// until the schema is upgraded, or cleanup could replay the request.
		persisted, _ := saved.Object["status"].(fields)
		if handled != "" && persisted["lastHandledRequestAt"] != handled {
			return false, fmt.Errorf("upgrade the BackupPolicy CRD to persist status.lastHandledRequestAt")
		}
	}
	for _, b := range expired {
		uid, rv := b.GetUID(), b.GetResourceVersion()
		err := api.Delete(ctx, b.GetName(), meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &rv}})
		if err != nil && !apierrors.IsNotFound(err) {
			return changed, err
		}
	}
	return changed || len(expired) > 0, nil
}
