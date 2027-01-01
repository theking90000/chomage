package main

import (
	"errors"
	"testing"
	"time"

	"github.com/theking90000/chomage/base"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
	ktest "k8s.io/client-go/testing"
)

func policy() *object {
	p := &object{Object: fields{"apiVersion": group + "/v1", "kind": "BackupPolicy", "spec": fields{
		"schedule": "0 * * * *", "source": "library", "sourceNamespace": "photos", "repository": "primary", "historyLimit": int64(1), "retention": fields{"daily": int64(7)},
	}}}
	p.SetName("hourly")
	p.SetNamespace("central")
	p.SetUID("policy-1")
	p.SetGeneration(1)
	p.SetCreationTimestamp(meta.NewTime(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)))
	return p
}

func TestSchedule(t *testing.T) {
	p := policy()
	now := time.Date(2026, 7, 10, 14, 30, 17, 0, time.UTC)
	for _, tc := range []struct{ cron, zone, want, next, reason string }{
		{"* * * * *", "UTC", "14:30", "14:31", ""},
		{"0 2 * * *", "Europe/Paris", "00:00", "00:00", ""},
		{"0 3 * * *", "Asia/Kathmandu", "21:15", "21:15", ""},
		{"60 * * * *", "", "", "", "InvalidSchedule"},
		{"0 0 31 2 *", "", "", "", "InvalidSchedule"},
		{"@daily", "", "", "", "InvalidSchedule"},
		{"* * * * *", "bad/zone", "", "", "InvalidTimeZone"},
	} {
		due, next, reason := occurrences(p, fields{"schedule": tc.cron, "timeZone": tc.zone}, nil, now)
		if reason != tc.reason || reason == "" && (due.Format("15:04") != tc.want || next.Format("15:04") != tc.next || due.After(now) || !next.After(now)) {
			t.Error(tc, due, next, reason)
		}
	}
}

func TestPolicyLifecycle(t *testing.T) {
	ctx := t.Context()
	p := policy()
	c := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{policies: "BackupPolicyList", backups: "BackupList"}, p)
	api := c.Resource(policies).Namespace(p.GetNamespace())
	runs := c.Resource(backups).Namespace(p.GetNamespace())
	now := p.GetCreationTimestamp().Time
	s := scheduler{c, func() time.Time { return now }}
	get := func() *object {
		t.Helper()
		o, err := api.Get(ctx, p.GetName(), meta.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	pass := func(phase string) fields {
		t.Helper()
		if _, err := s.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
		st := get().Object["status"].(fields)
		if st["phase"] != phase {
			t.Fatal(st)
		}
		return st
	}
	edit := func(suspend bool) {
		t.Helper()
		o := get()
		o.Object["spec"].(fields)["suspend"] = suspend
		o.SetGeneration(o.GetGeneration() + 1)
		if _, err := api.Update(ctx, o, meta.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	finish := func(name, phase string) {
		t.Helper()
		b, err := runs.Get(ctx, name, meta.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		b.Object["status"] = fields{"phase": phase, "completedAt": now.Format(time.RFC3339), "snapshot": "abc", "jobName": "worker", "cleanup": "Complete"}
		if _, err := runs.UpdateStatus(ctx, b, meta.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	pass("Scheduled")
	now = now.Add(27*time.Hour + 5*time.Minute)
	// Lose the policy update after creation, then recover from the owned Backup.
	fail := true
	c.PrependReactor("update", "backuppolicies", func(a ktest.Action) (bool, runtime.Object, error) {
		if fail {
			fail = false
			return true, nil, errors.New("lost write")
		}
		return false, nil, nil
	})
	if _, err := s.Reconcile(ctx); err == nil {
		t.Fatal("expected write error")
	}
	st := pass("Running")
	first := st["activeBackup"].(string)
	list, err := runs.List(ctx, meta.ListOptions{})
	if err != nil || len(list.Items) != 1 || st["lastScheduleTime"] != "2026-01-02T03:00:00Z" {
		t.Fatal(list, st, err)
	}
	b := &list.Items[0]
	spec := b.Object["spec"].(fields)
	if !meta.IsControlledBy(b, p) || spec["sourceNamespace"] != "photos" || spec["schedule"] != nil || spec["retention"] == nil || spec["historyLimit"] != nil {
		t.Fatal(b)
	}
	c.ClearActions()
	if result, err := s.Reconcile(ctx); err != nil || result.State != base.Converged || len(c.Actions()) != 2 {
		t.Fatal(result, err, c.Actions())
	}
	now = now.Add(time.Hour)
	if pass("Running")["activeBackup"] != first {
		t.Fatal("overlap")
	}
	edit(true)
	if pass("Suspended")["activeBackup"] != first {
		t.Fatal("interrupted")
	}
	finish(first, "Succeeded")
	success := pass("Suspended")["lastSuccessfulTime"]
	if success != now.Format(time.RFC3339) {
		t.Fatal(success)
	}
	now = now.Add(24 * time.Hour)
	edit(false)
	pass("Scheduled")
	now = now.Add(time.Hour)
	second := pass("Running")["activeBackup"].(string)
	finish(second, "Failed")
	st = pass("Scheduled")
	history := st["history"].([]any)
	if len(history) != 1 || history[0].(fields)["name"] != second || st["lastSuccessfulTime"] != success {
		t.Fatal(st)
	}
	list, err = runs.List(ctx, meta.ListOptions{})
	if err != nil || len(list.Items) != 1 || list.Items[0].GetName() != second {
		t.Fatal(list, err)
	}
}

func TestCleanupAndMissedOverlap(t *testing.T) {
	ctx := t.Context()
	p := policy()
	start := p.GetCreationTimestamp().Time
	now := start.Add(3*time.Hour + 10*time.Minute)
	old := newBackup(p, p.Object["spec"].(fields), start.Add(time.Hour), "")
	old.Object["status"] = fields{"phase": "Failed", "jobName": "worker"}
	recent := newBackup(p, p.Object["spec"].(fields), start.Add(2*time.Hour), "")
	recent.Object["status"] = fields{"phase": "Succeeded", "completedAt": now.Format(time.RFC3339)}
	manual := old.DeepCopy()
	manual.SetName("manual")
	manual.SetOwnerReferences(nil)
	manual.Object["status"] = fields{"phase": "Succeeded"}
	c := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{policies: "BackupPolicyList", backups: "BackupList"}, p, old, recent, manual)
	s := scheduler{c, func() time.Time { return now }}
	for _, count := range []int{3, 2} {
		if _, err := s.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
		api := c.Resource(backups).Namespace(p.GetNamespace())
		list, err := api.List(ctx, meta.ListOptions{})
		if err != nil || len(list.Items) != count {
			t.Fatal(list, err)
		}
		if _, err := api.Get(ctx, "manual", meta.GetOptions{}); err != nil {
			t.Fatal(err)
		}
		if count == 3 {
			old.Object["status"].(fields)["cleanup"] = "Complete"
			if _, err := api.UpdateStatus(ctx, old, meta.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestManualBackup(t *testing.T) {
	ctx := t.Context()
	p := policy()
	p.SetAnnotations(map[string]string{requestedAt: "first"})
	p.Object["spec"].(fields)["suspend"] = true
	c := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{policies: "BackupPolicyList", backups: "BackupList"}, p)
	api := c.Resource(policies).Namespace(p.GetNamespace())
	runs := c.Resource(backups).Namespace(p.GetNamespace())
	now := p.GetCreationTimestamp().Add(10 * time.Minute)
	s := scheduler{c, func() time.Time { return now }}
	pass := func() *object {
		t.Helper()
		if _, err := s.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
		o, err := api.Get(ctx, p.GetName(), meta.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	o := pass()
	if o.Object["status"].(fields)["activeBackup"] != nil {
		t.Fatal(o)
	}
	o.Object["spec"].(fields)["suspend"] = false
	o.SetGeneration(2)
	if _, err := api.Update(ctx, o, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	// Simulate losing the status write after creating the manual Backup.
	fail := true
	c.PrependReactor("update", "backuppolicies", func(a ktest.Action) (bool, runtime.Object, error) {
		if fail {
			fail = false
			return true, nil, errors.New("lost write")
		}
		return false, nil, nil
	})
	if _, err := s.Reconcile(ctx); err == nil {
		t.Fatal("expected write error")
	}
	now = now.Add(time.Minute)
	o = pass()
	st := o.Object["status"].(fields)
	if st["lastHandledRequestAt"] != "first" || st["lastScheduleTime"] != nil || st["nextScheduleTime"] != "2026-01-01T01:00:00Z" {
		t.Fatal(st)
	}
	first, err := runs.Get(ctx, st["activeBackup"].(string), meta.GetOptions{})
	if err != nil || first.GetAnnotations()[requestedAt] != "first" || !meta.IsControlledBy(first, p) || first.Object["spec"].(fields)["retention"] == nil {
		t.Fatal(first, err)
	}
	o.SetAnnotations(map[string]string{requestedAt: "second"})
	if _, err := api.Update(ctx, o, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if pass().Object["status"].(fields)["lastHandledRequestAt"] != "first" {
		t.Fatal("consumed request while busy")
	}
	first.Object["status"] = fields{"phase": "Succeeded", "completedAt": now.Format(time.RFC3339)}
	if _, err := runs.UpdateStatus(ctx, first, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	st = pass().Object["status"].(fields)
	if st["lastHandledRequestAt"] != "second" || st["activeBackup"] == first.GetName() || st["history"].([]any)[0].(fields)["name"] != first.GetName() {
		t.Fatal(st)
	}
	pass()
	list, err := runs.List(ctx, meta.ListOptions{})
	if err != nil || len(list.Items) != 2 {
		t.Fatal(list, err)
	}
}
