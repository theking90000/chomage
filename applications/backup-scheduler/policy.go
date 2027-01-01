package main

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func newBackup(p *object, spec fields, due time.Time) *object {
	// UID and UTC minute identify the same request after a lost response.
	name := fmt.Sprintf("backup-%s-%s", p.GetUID(), due.Format("20060102-1504"))
	request := maps.Clone(spec)
	for _, key := range []string{"schedule", "timeZone", "suspend", "historyLimit"} {
		delete(request, key)
	}
	b := &object{Object: fields{"apiVersion": group + "/v1", "kind": "Backup", "spec": request}}
	b.SetNamespace(p.GetNamespace())
	b.SetName(name)
	b.SetAnnotations(map[string]string{scheduledAt: due.Format(time.RFC3339)})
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
		last = max(last, at)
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
	switch {
	case reason != "":
		status["phase"] = "Invalid"
		status["reason"] = reason
	case spec["suspend"] == true:
		status["phase"] = "Suspended"
	case status["activeBackup"] != nil:
		status["phase"] = "Running"
	// A previous run may have completed while the scheduler was offline.
	case !due.IsZero() && due.Format(time.RFC3339) > max(last, lastCompletion):
		b := newBackup(p, spec, due)
		if _, err := api.Create(ctx, b, meta.CreateOptions{}); err != nil {
			return false, err
		}
		last = due.Format(time.RFC3339)
		status["phase"] = "Running"
		status["activeBackup"] = b.GetName()
	}
	if last != "" {
		status["lastScheduleTime"] = last
	}
	changed := !reflect.DeepEqual(old, status)
	if changed {
		p.Object["status"] = status
		if _, err := s.client.Resource(policies).Namespace(ns).UpdateStatus(ctx, p, meta.UpdateOptions{}); err != nil {
			return false, err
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
