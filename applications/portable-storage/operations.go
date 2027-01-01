package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/theking90000/chomage/applications/backup/restic"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"
	clientretry "k8s.io/client-go/util/retry"
)

type operation struct {
	api     dynamic.ResourceInterface
	record  *object
	started time.Time
}

// A logical transfer has one record across retries. The CSI generation and
// previous recovery point distinguish new transfers from repeated attempts.
func (s store) begin(ctx context.Context, v *volume) (*operation, error) {
	x := v.State
	kind := "Backup"
	spec := fields{"repository": v.Spec.Policy.Backup.Repository, "externalVolume": fields{"driver": driver, "handle": v.Name}}
	resource := "backups"
	if x.Phase == "Attaching" {
		if x.Backup == "" {
			return nil, nil
		}
		kind = "Restore"
		resource = "restores"
		spec["snapshot"] = x.Backup
	}
	api := s.client.Resource(res("backup.chomage.dev", resource)).Namespace("chomage-portable")
	name := fmt.Sprintf("%s-%d-%d-%s", v.Name, x.Placement.Epoch, x.Completed, operationSuffix(x.Phase))
	o, err := api.Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		o = &object{Object: fields{"apiVersion": "backup.chomage.dev/v1", "kind": kind, "spec": spec}}
		o.SetName(name)
		o.SetNamespace("chomage-portable")
		o.SetLabels(map[string]string{driver + "/volume": v.Name, driver + "/generation": fmt.Sprint(x.Placement.Epoch)})
		o.SetOwnerReferences([]meta.OwnerReference{{APIVersion: group + "/v1", Kind: "PortableVolume", UID: v.UID, Name: v.Name, Controller: new(true)}})
		o, err = api.Create(ctx, o, meta.CreateOptions{})
	}
	if err != nil {
		return nil, err
	}
	if !meta.IsControlledBy(o, v) || str(o, "spec", "externalVolume", "driver") != driver || str(o, "spec", "externalVolume", "handle") != v.Name || str(o, "spec", "repository") != v.Spec.Policy.Backup.Repository || kind == "Restore" && str(o, "spec", "snapshot") != x.Backup {
		return nil, errors.New("transfer identity conflict")
	}
	start := time.Now().UTC()
	o.Object["status"] = fields{"phase": "Running", "reason": "NodeTransfer", "startedAt": start.Format(time.RFC3339)}
	o, err = api.UpdateStatus(ctx, o, meta.UpdateOptions{})
	if err != nil {
		return nil, err
	}
	return &operation{api, o, start}, nil
}

func operationSuffix(phase string) string {
	switch phase {
	case "Attaching":
		return "restore"
	case "Detaching":
		return "final"
	default:
		return "periodic"
	}
}

func (op *operation) finish(ctx context.Context, r restic.Report, err error) error {
	phase, reason := "Succeeded", "Completed"
	if err != nil {
		phase, reason = "Failed", "TransferFailed"
		if r.Reason != "" && r.Reason != "Completed" {
			reason = r.Reason
		}
		if apierrors.IsConflict(err) {
			reason = "PlacementChanged"
		}
	}
	result := fields{
		"phase": phase, "reason": reason,
		"startedAt": op.started.Format(time.RFC3339), "completedAt": time.Now().UTC().Format(time.RFC3339),
		"durationSeconds": int64(time.Since(op.started).Seconds()), "resticExitCode": int64(r.ExitCode),
		"bytesProcessed": r.BytesProcessed, "filesProcessed": r.FilesProcessed,
	}
	if op.record.GetKind() == "Backup" {
		result["bytesAdded"] = r.BytesAdded
		if r.Retention != nil {
			result["retention"] = fields{"phase": r.Retention.Phase, "reason": r.Retention.Reason}
		}
	}
	if snapshot := str(op.record, "spec", "snapshot"); snapshot != "" {
		result["snapshot"] = snapshot
	} else if r.Snapshot != "" {
		result["snapshot"] = r.Snapshot
	}
	if len(r.Warnings) > 0 {
		warnings := []any{}
		for _, w := range r.Warnings {
			warnings = append(warnings, w)
		}
		result["warnings"] = warnings
	}
	return clientretry.OnError(clientretry.DefaultRetry, apierrors.IsServerTimeout, func() error {
		o := op.record.DeepCopy()
		o.Object["status"] = result
		_, e := op.api.UpdateStatus(ctx, o, meta.UpdateOptions{})
		return e
	})
}

func (s *server) observedTransfer(ctx context.Context, v *volume, now int64) error {
	op, err := s.begin(ctx, v)
	if err != nil {
		return err
	}
	var report restic.Report
	transferCtx := ctx
	if v.State.Phase == "Attaching" && op != nil {
		var cancel context.CancelFunc
		transferCtx, cancel = context.WithCancel(ctx)
		defer cancel()
		go s.watchPreparation(transferCtx, v.Name, v.State.Placement, cancel)
	}
	err = s.transfer(transferCtx, v, now, &report)
	if op != nil {
		if e := op.finish(ctx, report, err); e != nil {
			return errors.Join(err, e)
		}
	}
	return err
}

// A cancelled preparation must also stop its Restic process. Never use the
// operation context to report the outcome after cancellation.
func (s store) watchPreparation(ctx context.Context, id string, placement copyInfo, cancel context.CancelFunc) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			v, err := s.load(ctx, id)
			if err != nil || v.State.Placement != placement || v.State.Phase != "Attaching" || v.State.Lost != 0 {
				cancel()
				return
			}
		}
	}
}
