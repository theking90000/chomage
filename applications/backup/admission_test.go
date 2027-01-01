package main

import (
	"context"
	"os"
	"strings"
	"testing"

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

func TestTransferAdmission(t *testing.T) {
	if testing.Short() {
		t.Skip("embedded API")
	}
	var host server.Reconciler
	defer host.Destroy()
	var inv inventory
	ctx := server.WithChild(t.Context(), compose.Group{resources.Definitions(os.DirFS("chart/crds")), &inv})
	for _, want := range []base.State{base.Pending, base.Converged} {
		if result, err := host.Reconcile(ctx); err != nil || result.State != want {
			t.Fatal(result, err)
		}
	}
	client, err := resources.ClientFromContext(inv.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		kind, key string
		r         resource
	}{{"Backup", "source", backups}, {"Restore", "destination", restores}} {
		t.Run(tc.kind, func(t *testing.T) {
			api := client.Resource(tc.r).Namespace("test")
			for _, name := range []string{"pvc", "external", "neither", "mixed", "missing-handle"} {
				spec := fields{"repository": "repo"}
				if tc.r == restores {
					spec["snapshot"] = strings.Repeat("a", 64)
				}
				if name == "pvc" || name == "mixed" {
					spec[tc.key] = "data"
				}
				if name == "external" || name == "mixed" {
					spec["externalVolume"] = fields{"driver": "example.test", "handle": "vol-123"}
				}
				if name == "missing-handle" {
					spec["externalVolume"] = fields{"driver": "example.test"}
				}
				o := request(tc.kind, name, spec)
				o.SetUID("")
				_, err := api.Create(ctx, o, meta.CreateOptions{})
				if name == "pvc" || name == "external" {
					if err != nil {
						t.Fatal(name, err)
					}
				} else if !apierrors.IsInvalid(err) {
					t.Fatal(name, err)
				}
			}
		})
	}
	for _, tc := range []struct {
		name string
		spec fields
	}{
		{"remote", fields{"source": "data", "sourceNamespace": "photos"}},
		{"invalid-namespace", fields{"source": "data", "sourceNamespace": "bad.ns"}},
		{"external-namespace", fields{"externalVolume": fields{"driver": "example.test", "handle": "vol-123"}, "sourceNamespace": "photos"}},
	} {
		tc.spec["repository"] = "repo"
		o := request("Backup", tc.name, tc.spec)
		o.SetUID("")
		live, err := client.Resource(backups).Namespace("test").Create(ctx, o, meta.CreateOptions{})
		if tc.name == "remote" {
			if err != nil || field(live, "spec", "sourceNamespace") != "photos" {
				t.Fatal(tc.name, err)
			}
		} else if !apierrors.IsInvalid(err) {
			t.Fatal(tc.name, err)
		}
	}
}
