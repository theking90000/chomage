// Backup Scheduler creates one immutable Backup per due policy occurrence.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/controller"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
)

type object = u.Unstructured
type fields = map[string]any

const group = "backup.chomage.dev"
const scheduledAt = group + "/scheduled-at"

var (
	policies = schema.GroupVersionResource{Group: group, Version: "v1", Resource: "backuppolicies"}
	backups  = schema.GroupVersionResource{Group: group, Version: "v1", Resource: "backups"}
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	client, watches, err := controller.InCluster(30 * time.Second)
	if err != nil {
		log.Fatal(err)
	}
	cfg := controller.Config{Interval: 15 * time.Second, Timeout: 5 * time.Minute, Watches: []controller.Watch{{Resource: policies}, {Resource: backups}}}
	if err := cfg.Run(ctx, scheduler{client, time.Now}, watches); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}

type scheduler struct {
	client dynamic.Interface
	now    func() time.Time
}

func (s scheduler) Reconcile(ctx context.Context) (base.Result, error) {
	list, err := s.client.Resource(policies).List(ctx, meta.ListOptions{})
	if err != nil {
		return base.Result{}, err
	}
	runs, err := s.client.Resource(backups).List(ctx, meta.ListOptions{})
	if err != nil {
		return base.Result{}, err
	}
	byOwner := map[types.UID][]*object{}
	for i := range runs.Items {
		b := &runs.Items[i]
		if owner := meta.GetControllerOf(b); owner != nil && owner.Kind == "BackupPolicy" && owner.APIVersion == group+"/v1" {
			byOwner[owner.UID] = append(byOwner[owner.UID], b)
		}
	}
	result := base.Result{State: base.Converged}
	var failures []error
	for i := range list.Items {
		p := &list.Items[i]
		if p.GetDeletionTimestamp() != nil {
			continue
		}
		changed, err := s.sync(ctx, p, byOwner[p.GetUID()], s.now().UTC())
		if err != nil {
			failures = append(failures, fmt.Errorf("%s/%s: %w", p.GetNamespace(), p.GetName(), err))
		}
		if changed {
			result.State = base.Pending
		} else if status, _ := p.Object["status"].(fields); status["phase"] == "Invalid" && result.State != base.Pending {
			result = base.Result{State: base.Blocked, Message: fmt.Sprintf("%s/%s: %v", p.GetNamespace(), p.GetName(), status["reason"])}
		}
	}
	return result, errors.Join(failures...)
}
