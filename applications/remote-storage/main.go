// Remote Storage publishes rclone configuration and CSI StorageClasses.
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
	remotes = resource{Group: "storage.chomage.dev", Version: "v1", Resource: "rcloneremotes"}
	offers  = resource{Group: remotes.Group, Version: "v1", Resource: "remotestorageclasses"}
	classes = resource{Group: "storage.k8s.io", Version: "v1", Resource: "storageclasses"}
	secrets = resource{Version: "v1", Resource: "secrets"}
)

type reconciler struct {
	client    dynamic.Interface
	namespace string
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	client, watches, err := controller.InCluster(30 * time.Second)
	if err != nil {
		log.Fatal(err)
	}
	c := reconciler{client, os.Getenv("WORKER_NAMESPACE")}
	if c.namespace == "" {
		log.Fatal("WORKER_NAMESPACE required")
	}
	cfg := controller.Config{Interval: 30 * time.Second, Timeout: 5 * time.Minute, WakeOnReconnect: true, Watches: []controller.Watch{
		{Resource: remotes, GenerationOnly: true}, {Resource: offers, GenerationOnly: true}, {Resource: classes},
		{Resource: secrets, Namespace: c.namespace},
	}}
	if err := cfg.Run(ctx, c, watches); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}

func field(o *object, path ...string) string {
	s, _, _ := u.NestedString(o.Object, path...)
	return s
}

func (c reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	var results []base.Result
	var errs []error
	for _, kind := range []resource{remotes, offers} {
		list, err := c.client.Resource(kind).List(ctx, meta.ListOptions{})
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for i := range list.Items {
			o := &list.Items[i]
			if o.GetDeletionTimestamp() != nil {
				continue
			}
			var r base.Result
			if kind == remotes {
				r, err = c.syncRemote(ctx, o)
			} else {
				r, err = c.syncClass(ctx, o)
			}
			if err != nil {
				_, statusErr := c.report(ctx, kind, o, "ObservationFailed", "Check controller logs and API permissions.")
				err = errors.Join(err, statusErr)
				errs = append(errs, fmt.Errorf("%s/%s: %w", kind.Resource, o.GetName(), err))
			}
			results = append(results, r)
		}
	}
	return compose.Merge(results...), errors.Join(errs...)
}
