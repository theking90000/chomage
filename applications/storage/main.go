// Storage reconciles LocalStorage declarations into static local PVs.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"reflect"
	"slices"
	"syscall"
	"time"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/controller"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

type object = u.Unstructured
type fields = map[string]any
type resource = schema.GroupVersionResource

var (
	locals  = resource{Group: "storage.chomage.dev", Version: "v1", Resource: "localstorages"}
	pools   = resource{Group: locals.Group, Version: "v1", Resource: "storagepools"}
	nodes   = resource{Version: "v1", Resource: "nodes"}
	volumes = resource{Version: "v1", Resource: "persistentvolumes"}
	jobs    = resource{Group: "batch", Version: "v1", Resource: "jobs"}
)

const (
	finalizer = "storage.chomage.dev/local"
	owner     = "storage.chomage.dev/local-uid"
)

type reconciler struct {
	client           dynamic.Interface
	namespace, image string
}

func main() {
	if len(os.Args) > 1 {
		if len(os.Args) != 4 || os.Args[1] != "worker" {
			log.Fatal("expected worker PATH FILESYSTEM_UUID")
		}
		if err := prepare("/pool", os.Args[2], os.Args[3]); err != nil {
			log.Fatal(err)
		}
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	client, watches, err := controller.InCluster(30 * time.Second)
	if err != nil {
		log.Fatal(err)
	}
	c := reconciler{client, os.Getenv("WORKER_NAMESPACE"), os.Getenv("IMAGE")}
	if c.namespace == "" || c.image == "" {
		log.Fatal("WORKER_NAMESPACE and IMAGE required")
	}
	cfg := controller.Config{Interval: 30 * time.Second, Timeout: 5 * time.Minute, WakeOnReconnect: true, Watches: []controller.Watch{
		{Resource: locals, Revision: func(o *object) string {
			return fmt.Sprintf("%d/%t/%t", o.GetGeneration(), o.GetDeletionTimestamp() != nil, slices.Contains(o.GetFinalizers(), finalizer))
		}},
		{Resource: pools}, {Resource: volumes},
		{Resource: nodes, Revision: func(o *object) string { return o.GetLabels()["kubernetes.io/hostname"] }},
		{Resource: jobs, Namespace: c.namespace, LabelSelector: owner},
	}}
	if err := cfg.Run(ctx, c, watches); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}

func field(o *object, path ...string) string {
	s, _, _ := u.NestedString(o.Object, path...)
	return s
}

func condition(o *object, kind string) fields {
	cs, _, _ := u.NestedSlice(o.Object, "status", "conditions")
	for _, item := range cs {
		m, _ := item.(fields)
		if m["type"] == kind {
			return m
		}
	}
	return nil
}

func (c reconciler) api(r resource) dynamic.ResourceInterface {
	if r == jobs {
		return c.client.Resource(r).Namespace(c.namespace)
	}
	return c.client.Resource(r)
}

func (c reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	list, err := c.api(locals).List(ctx, meta.ListOptions{})
	if err != nil {
		return base.Result{}, err
	}
	var results []base.Result
	var errs []error
	for i := range list.Items {
		o := &list.Items[i]
		if ctx.Err() != nil {
			return base.Result{}, ctx.Err()
		}
		result, err := c.sync(ctx, o, list.Items)
		if err != nil {
			errs = append(errs, fmt.Errorf("LocalStorage/%s: %w", o.GetName(), err))
		}
		results = append(results, result)
	}
	return compose.Merge(results...), errors.Join(errs...)
}

// Preserve pinned identities across outages. Only transition the timestamp
// when readiness changes, and never write an unchanged status.
func (c reconciler) report(ctx context.Context, o *object, status fields, reason, message string) (base.Result, error) {
	ready, state := "False", base.Blocked
	switch reason {
	case "Provisioned":
		ready, state = "True", base.Converged
	case "ObservationFailed":
		ready, state = "Unknown", base.Unknown
	}
	old := condition(o, "Ready")
	transition := old["lastTransitionTime"]
	if old["status"] != ready || transition == nil {
		transition = time.Now().UTC().Format(time.RFC3339)
	}
	status["conditions"] = []any{fields{"type": "Ready", "status": ready, "reason": reason, "message": message, "observedGeneration": o.GetGeneration(), "lastTransitionTime": transition}}
	if reflect.DeepEqual(o.Object["status"], status) {
		if state == base.Converged {
			return base.Result{State: state}, nil
		}
		return base.Result{State: state, Message: "LocalStorage/" + o.GetName() + ": " + message}, nil
	}
	o.Object["status"] = status
	_, err := c.api(locals).UpdateStatus(ctx, o, meta.UpdateOptions{})
	return base.Result{State: base.Pending}, err
}
