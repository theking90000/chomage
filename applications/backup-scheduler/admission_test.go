package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type inventory struct{ ctx context.Context }

func (i *inventory) Reconcile(ctx context.Context) (base.Result, error) {
	i.ctx = ctx
	return base.Result{State: base.Converged}, nil
}

func TestPolicyAdmission(t *testing.T) {
	if testing.Short() {
		t.Skip("embedded API")
	}
	var host server.Reconciler
	defer host.Destroy()
	var inv inventory
	ctx := server.WithChild(t.Context(), compose.Group{resources.Definitions(os.DirFS("chart/crds")), resources.Definitions(os.DirFS("../backup/chart/crds")), &inv})
	for _, want := range []base.State{base.Pending, base.Converged} {
		if result, err := host.Reconcile(ctx); err != nil || result.State != want {
			t.Fatal(result, err)
		}
	}
	client, err := resources.ClientFromContext(inv.ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := policy()
	p.SetUID("")
	p.SetCreationTimestamp(meta.Time{})
	p.SetGeneration(0)
	spec := p.Object["spec"].(fields)
	api := client.Resource(policies).Namespace(p.GetNamespace())
	spec["historyLimit"] = int64(0)
	if _, err := api.Create(ctx, p, meta.CreateOptions{}); !apierrors.IsInvalid(err) {
		t.Fatal(err)
	}
	delete(spec, "historyLimit")
	// A manual request and a due cron slot should produce a single Backup.
	p.SetAnnotations(map[string]string{requestedAt: "123"})
	live, err := api.Create(ctx, p, meta.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defaults := live.Object["spec"].(fields)
	if defaults["historyLimit"] != int64(10) || defaults["timeZone"] != "UTC" || defaults["suspend"] != false {
		t.Fatal(defaults)
	}
	s := scheduler{client, func() time.Time { return live.GetCreationTimestamp().Add(2 * time.Hour) }}
	if _, err := s.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	list, err := client.Resource(backups).Namespace(p.GetNamespace()).List(ctx, meta.ListOptions{})
	if err != nil || len(list.Items) != 1 || list.Items[0].Object["spec"].(fields)["sourceNamespace"] != "photos" {
		t.Fatal(list, err)
	}
	saved, err := api.Get(ctx, p.GetName(), meta.GetOptions{})
	if err != nil || saved.Object["status"].(fields)["lastHandledRequestAt"] != "123" || list.Items[0].GetAnnotations()[requestedAt] != "123" {
		t.Fatal(saved, err)
	}
	if result, err := s.Reconcile(ctx); err != nil || result.State != base.Converged {
		t.Fatal(result, err)
	}
}
