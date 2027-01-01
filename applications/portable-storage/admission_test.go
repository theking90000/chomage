package main

import (
	"context"
	"github.com/theking90000/chomage/applications/backup/restic"
	"os"
	"strings"
	"testing"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/resources"
	apiserver "github.com/theking90000/chomage/packages/resources/server"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type inventory struct{ ctx context.Context }

func (i *inventory) Reconcile(ctx context.Context) (base.Result, error) {
	i.ctx = ctx
	return base.Result{State: base.Converged}, nil
}

func TestAdmissionAndStaleWriter(t *testing.T) {
	if testing.Short() {
		t.Skip("embedded Kubernetes API")
	}
	var host apiserver.Reconciler
	defer host.Destroy()
	var inv inventory
	ctx := apiserver.WithChild(t.Context(), compose.Group{resources.Definitions(os.DirFS("chart/crds")), resources.Definitions(os.DirFS("../backup/chart/crds")), resources.Definitions(os.DirFS("../../packages/storagepool/crds")), &inv})
	for _, want := range []base.State{base.Pending, base.Converged} {
		if res, err := host.Reconcile(ctx); err != nil || res.State != want {
			t.Fatal(res, err)
		}
	}
	client, err := resources.ClientFromContext(inv.ctx)
	if err != nil {
		t.Fatal(err)
	}
	api := client.Resource(policies)
	pc := &object{Object: fields{"apiVersion": group + "/v1", "kind": "PortableStorageClass", "metadata": fields{"name": "fast"}, "spec": fields{"backup": fields{"repository": "repo"}, "poolSelector": fields{"matchLabels": fields{"disk": "ssd"}}}}}
	created, err := api.Create(ctx, pc, meta.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if str(created, "spec", "reattachPolicy") != "Strict" || str(created, "spec", "cache", "retention") != "72h" {
		t.Fatal(created)
	}
	created.Object["spec"].(fields)["reattachPolicy"] = "Optimistic"
	if _, err = api.Update(ctx, created, meta.UpdateOptions{}); !apierrors.IsInvalid(err) {
		t.Fatal("mutable policy", err)
	}
	s := store{client}
	v := testVolume()
	v.Spec.Policy.Backup.Repository = "repo"
	if err = s.save(ctx, v); err != nil {
		t.Fatal(err)
	}
	a, err := s.load(ctx, v.Name)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.load(ctx, v.Name)
	if err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"Attached", "Attaching"} {
		copy := *a
		copy.State.Phase = phase
		copy.State.Backup = strings.Repeat("a", 64)
		op, e := s.begin(ctx, &copy)
		if e != nil {
			t.Fatal(e)
		}
		if str(op.record, "status", "phase") != "Running" {
			t.Fatal(op.record)
		}
		if e = op.finish(ctx, restic.Report{BytesProcessed: 123, Snapshot: copy.State.Backup}, nil); e != nil {
			t.Fatal(e)
		}
		result, e := op.api.Get(ctx, op.record.GetName(), meta.GetOptions{})
		if e != nil {
			t.Fatal(e)
		}
		if str(result, "status", "phase") != "Succeeded" || str(result, "status", "snapshot") != copy.State.Backup || str(result, "spec", "externalVolume", "driver") != driver || str(result, "spec", "externalVolume", "handle") != a.Name {
			t.Fatal(result)
		}
		result.SetResourceVersion("")
		result.SetName("mixed")
		key := "source"
		if phase == "Attaching" {
			key = "destination"
		}
		result.Object["spec"].(fields)[key] = "other"
		if _, e = op.api.Create(ctx, result, meta.CreateOptions{}); !apierrors.IsInvalid(e) {
			t.Fatal("ambiguous request", e)
		}
	}
	a.State.Placement = copyInfo{Node: "a", Epoch: 1}
	a.State.Phase = "Reserved"
	b.State.Placement = copyInfo{Node: "b", Epoch: 1}
	b.State.Phase = "Reserved"
	if err = s.save(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err = s.save(ctx, b); !apierrors.IsConflict(err) {
		t.Fatal("stale placement overwrote winner", err)
	}
	b.State.Cache = []copyInfo{{Node: "c", Epoch: 1}}
	if err = s.retireCache(ctx, b, 0); !apierrors.IsConflict(err) {
		t.Fatal("stale cache cleanup overwrote winner", err)
	}

	t.Run("ReacquireSamePool", func(t *testing.T) {
		pool := testPool("a")
		pool.SetResourceVersion("")
		pool.SetUID("")
		pool.Object["spec"].(fields)["system"] = fields{}
		status := pool.Object["status"].(fields)
		condition := status["conditions"].([]any)[0].(fields)
		condition["message"], condition["reason"], condition["lastTransitionTime"] = "mounted", "Mounted", "2026-01-01T00:00:00Z"
		api := client.Resource(pools)
		pool, err := api.Create(ctx, pool, meta.CreateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		pool.Object["status"] = status
		pool, err = api.UpdateStatus(ctx, pool, meta.UpdateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		a.State.Placement.Pool = "a"
		a.State.Placement.UID = string(pool.GetUID())
		if err = s.hold(ctx, a); err != nil {
			t.Fatal(err)
		}
		// Cleanup has read the pool and checked the old volume. Before its
		// write lands, the scheduler reserves the same path and size again.
		stale, err := api.Get(ctx, "a", meta.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		a.State.Placement.Epoch++
		if err = s.hold(ctx, a); err != nil {
			t.Fatal(err)
		}
		stale.SetAnnotations(nil)
		stale.SetFinalizers(nil)
		if _, err = api.Update(ctx, stale, meta.UpdateOptions{}); !apierrors.IsConflict(err) {
			t.Fatal("stale cleanup could remove the new hold", err)
		}
		a.State.Phase = "Attaching"
		if err = s.hold(ctx, a); err != nil {
			t.Fatal(err)
		}
	})
}
