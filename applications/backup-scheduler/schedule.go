package main

import (
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/robfig/cron/v3"
)

var parser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

// Use the persisted next occurrence as a cursor. Editing a policy starts a
// new schedule so resuming never replays the suspended interval.
func occurrences(p *object, spec, old fields, now time.Time) (due, next time.Time, reason string) {
	zone, _ := spec["timeZone"].(string)
	if zone == "" {
		zone = "UTC"
	}
	loc, err := time.LoadLocation(zone)
	if err != nil || zone == "Local" {
		return due, next, "InvalidTimeZone"
	}
	expr, _ := spec["schedule"].(string)
	if len(strings.Fields(expr)) != 5 || strings.Contains(expr, "=") {
		return due, next, "InvalidSchedule"
	}
	plan, err := parser.Parse(expr)
	if err != nil {
		return due, next, "InvalidSchedule"
	}
	after := func(t time.Time) time.Time { return plan.Next(t.In(loc)).UTC() }
	next = after(now)
	if next.IsZero() {
		return due, next, "InvalidSchedule"
	}
	if spec["suspend"] == true {
		return due, time.Time{}, ""
	}
	if old["observedGeneration"] == nil {
		due = after(p.GetCreationTimestamp().Time)
	} else if old["observedGeneration"] == p.GetGeneration() {
		cursor, _ := old["nextScheduleTime"].(string)
		due, _ = time.Parse(time.RFC3339, cursor)
	}
	if due.IsZero() || due.After(now) {
		return time.Time{}, next, ""
	}
	// Find the last missed occurrence without walking every minute of an outage.
	upper := now
	for upper.Sub(due) >= time.Minute {
		mid := due.Add(upper.Sub(due) / 2)
		candidate := after(mid)
		if candidate.IsZero() || candidate.After(now) {
			upper = mid
		} else {
			due = candidate
		}
	}
	return due, next, ""
}
