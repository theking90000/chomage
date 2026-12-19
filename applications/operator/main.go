// The Application controller only speaks to the two namespaced Kubernetes APIs.
// Flux owns the Application spec and Helm owns the release lifecycle.
package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"

	"github.com/theking90000/chomage/configuration/intent"
)

var (
	applications = schema.GroupVersionResource{Group: "chomage.dev", Version: "v1", Resource: "applications"}
	releases     = schema.GroupVersionResource{Group: "helm.toolkit.fluxcd.io", Version: "v2", Resource: "helmreleases"}
)

type controller struct {
	apps, helm, system dynamic.ResourceInterface
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	if len(os.Args) != 2 || os.Args[1] == "" {
		return errors.New("expected the workload namespace")
	}
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return errors.New("in-cluster configuration unavailable")
	}
	client, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return errors.New("cannot initialize Kubernetes client")
	}
	c := controller{
		apps:   client.Resource(applications).Namespace(os.Args[1]),
		helm:   client.Resource(releases).Namespace(os.Args[1]),
		system: client.Resource(releases).Namespace(intent.OperatorNamespace),
	}
	q := workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[string]())
	defer q.ShutDown()
	enqueue := func(obj any) {
		if tombstone, ok := obj.(cache.DeletedFinalStateUnknown); ok {
			obj = tombstone.Obj
		}
		if o, ok := obj.(*unstructured.Unstructured); ok {
			q.Add(o.GetName())
		}
	}
	for _, api := range []dynamic.ResourceInterface{c.apps, c.helm} {
		informer := cache.NewSharedInformer(&cache.ListWatch{
			ListWithContextFunc:  func(ctx context.Context, opts metav1.ListOptions) (runtime.Object, error) { return api.List(ctx, opts) },
			WatchFuncWithContext: api.Watch,
		}, &unstructured.Unstructured{}, 10*time.Minute)
		if _, err := informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
			AddFunc: enqueue, UpdateFunc: func(_, obj any) { enqueue(obj) }, DeleteFunc: enqueue,
		}); err != nil {
			return err
		}
		go informer.Run(ctx.Done())
	}
	context.AfterFunc(ctx, q.ShutDown)
	for {
		name, done := q.Get()
		if done {
			return nil
		}
		attempt, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := c.reconcile(attempt, name)
		cancel()
		if err != nil {
			// API errors can include the submitted values.
			log.Printf("Application %s reconciliation failed, retrying", name)
			q.AddRateLimited(name)
		} else {
			q.Forget(name)
		}
		q.Done(name)
	}
}
