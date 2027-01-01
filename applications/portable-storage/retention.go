package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func ownedRecord(o *object, v *volume) bool {
	return meta.IsControlledBy(o, v) && str(o, "spec", "externalVolume", "driver") == driver && str(o, "spec", "externalVolume", "handle") == v.Name && str(o, "spec", "repository") == v.Spec.Policy.Backup.Repository
}

// A reporting account cannot authorize deletion of another volume's data.
// Match both the pinned repository and the immutable contract inside Restic.
func (r repository) forget(ctx context.Context, v *volume, id string) error {
	if !digest.MatchString(id) || id == v.State.Backup {
		return fmt.Errorf("protected snapshot")
	}
	b, err := r.run(ctx, "", "cat", "snapshot", id)
	if err != nil {
		// A successful forget can precede a lost API delete response.
		// Confirm absence in the pinned repository before dropping the record.
		index, e := r.run(ctx, "", "snapshots")
		var entries []struct{ ID string }
		if e != nil || json.Unmarshal(index, &entries) != nil || entries == nil {
			return err
		}
		for _, entry := range entries {
			if !digest.MatchString(entry.ID) || entry.ID == id {
				return err
			}
		}
		return nil
	}
	var snap struct {
		Hostname string
		Tags     []string
	}
	if json.Unmarshal(b, &snap) != nil || snap.Hostname != v.Name {
		return fmt.Errorf("snapshot owner mismatch")
	}
	for _, tag := range snap.Tags {
		raw, ok := strings.CutPrefix(tag, "contract=")
		if !ok {
			continue
		}
		data, e := base64.RawURLEncoding.DecodeString(raw)
		var contract spec
		if e != nil || json.Unmarshal(data, &contract) != nil || contract.UID != v.Spec.UID || contract.RepositoryID != v.Spec.RepositoryID {
			return fmt.Errorf("snapshot contract mismatch")
		}
		_, err = r.run(ctx, "", "forget", id)
		return err
	}
	return fmt.Errorf("unowned snapshot")
}

func recordExpired(o *object, v *volume, now time.Time) bool {
	if !ownedRecord(o, v) || o.GetDeletionTimestamp() != nil || v.State.Receipt != nil && v.State.Receipt.UID == o.GetUID() {
		return false
	}
	completed, err := time.Parse(time.RFC3339, str(o, "status", "completedAt"))
	if err != nil {
		return false
	}
	age := now.Sub(completed)
	switch str(o, "status", "phase") {
	case "Failed":
		return age >= 30*24*time.Hour
	case "Succeeded":
		if o.GetKind() == "Restore" {
			return age >= 7*24*time.Hour
		}
		return str(o, "status", "snapshot") != v.State.Backup && age >= time.Duration(seconds(v.Spec.Policy.Backup.Retention))*time.Second
	}
	return false
}

func (s store) retention(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if err := s.collect(ctx, time.Now()); err != nil {
			log.Printf("transfer retention: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Keep the historical index in the existing namespaced records. Only
// completed operations qualify. No repository-wide forget policy is used.
func (s store) collect(ctx context.Context, now time.Time) error {
	l, err := s.client.Resource(volumes).List(ctx, meta.ListOptions{})
	if err != nil {
		return err
	}
	known := map[string]*volume{}
	protected := map[string]bool{}
	for i := range l.Items {
		v, e := decode(&l.Items[i])
		if e != nil {
			return e
		}
		known[v.Name] = v
		protected[v.State.Backup] = true
	}
	for _, kind := range []string{"restores", "backups"} {
		api := s.client.Resource(res("backup.chomage.dev", kind)).Namespace(namespace)
		opts := meta.ListOptions{LabelSelector: driver + "/volume", Limit: 250}
		for {
			page, err := api.List(ctx, opts)
			if err != nil {
				return err
			}
			for i := range page.Items {
				o := &page.Items[i]
				v := known[o.GetLabels()[driver+"/volume"]]
				if v == nil || !ownedRecord(o, v) {
					continue
				}
				if phase := str(o, "status", "phase"); phase == "Running" || phase == "" {
					// A cancelled or superseded attempt has no worker left to report it.
					if v.State.Receipt != nil || o.GetName() == transferName(v) {
						continue
					}
					fresh, e := s.load(ctx, v.Name)
					if e != nil || fresh.ResourceVersion != v.ResourceVersion {
						continue
					}
					start, e := time.Parse(time.RFC3339, str(o, "status", "startedAt"))
					if phase == "" {
						start = o.GetCreationTimestamp().Time
						e = nil
					}
					if e != nil || start.IsZero() || now.Sub(start) < time.Minute {
						continue
					}
					_ = (&operation{api, o, start}).interrupted(ctx, now)
					continue
				}
				if !recordExpired(o, v, now) {
					continue
				}
				if kind == "backups" && str(o, "status", "phase") == "Succeeded" {
					id := str(o, "status", "snapshot")
					if protected[id] {
						continue
					}
					r, e := s.repository(ctx, v)
					if e == nil {
						e = r.forget(ctx, v, id)
					}
					if e != nil {
						log.Printf("retention blocked for %s: %v", o.GetName(), e)
						continue
					}
				}
				uid, rv := o.GetUID(), o.GetResourceVersion()
				if e := api.Delete(ctx, o.GetName(), meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &rv}}); e != nil && !apierrors.IsNotFound(e) {
					log.Printf("record cleanup: %v", e)
				}
			}
			opts.Continue = page.GetContinue()
			if opts.Continue == "" {
				break
			}
		}
	}
	return nil
}
func (op *operation) interrupted(ctx context.Context, now time.Time) error {
	o := op.record.DeepCopy()
	o.Object["status"] = fields{"phase": "Failed", "reason": "Superseded", "startedAt": op.started.Format(time.RFC3339), "completedAt": now.UTC().Format(time.RFC3339)}
	_, err := op.api.UpdateStatus(ctx, o, meta.UpdateOptions{})
	return err
}
