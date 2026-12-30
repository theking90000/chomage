// Storage provisions local PVs for scheduled claims.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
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
	locals  = resource{Group: "storage.chomage.dev", Version: "v1", Resource: "localstorageclasses"}
	pools   = resource{Group: locals.Group, Version: "v1", Resource: "storagepools"}
	classes = resource{Group: "storage.k8s.io", Version: "v1", Resource: "storageclasses"}
	claims  = resource{Version: "v1", Resource: "persistentvolumeclaims"}
	nodes   = resource{Version: "v1", Resource: "nodes"}
	volumes = resource{Version: "v1", Resource: "persistentvolumes"}
	jobs    = resource{Group: "batch", Version: "v1", Resource: "jobs"}
)

const (
	provisioner  = "storage.chomage.dev"
	owner        = provisioner + "/claim"
	existingPath = provisioner + "/existingPath"
	selectedNode = "volume.kubernetes.io/selected-node"
	hostname     = "kubernetes.io/hostname"
	reservation  = provisioner + "/path-"
)

type reconciler struct {
	client           dynamic.Interface
	namespace, image string
}

func main() {
	if len(os.Args) > 1 {
		if len(os.Args) != 3 || os.Args[1] != "create" && os.Args[1] != "verify" {
			log.Fatal("expected create|verify PATH")
		}
		if err := prepare("/pool", os.Args[2], os.Args[1] == "create"); err != nil {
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
		{Resource: locals, GenerationOnly: true}, {Resource: classes}, {Resource: claims},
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
	var results []base.Result
	var errs []error
	record := func(name string, r base.Result, err error) {
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			return
		}
		if r.Message != "" {
			r.Message = name + ": " + r.Message
		}
		results = append(results, r)
	}
	// Read reservations before claims so a new claim cannot look abandoned.
	inventory, err := c.api(pools).List(ctx, meta.ListOptions{})
	if err != nil {
		return base.Result{}, err
	}
	pvcs, err := c.api(claims).List(ctx, meta.ListOptions{})
	if err != nil {
		return base.Result{}, err
	}
	waiting := map[string]string{}
	for i := range pvcs.Items {
		o := &pvcs.Items[i]
		if o.GetDeletionTimestamp() != nil || field(o, "spec", "volumeName") != "" || o.GetAnnotations()[selectedNode] == "" || field(o, "status", "phase") != "Pending" {
			continue
		}
		if driver := o.GetAnnotations()["volume.kubernetes.io/storage-provisioner"]; driver != "" && driver != provisioner {
			continue
		}
		name := field(o, "spec", "storageClassName")
		if name == "" || o.GetUID() == "" {
			continue
		}
		sc, err := c.get(ctx, classes, name)
		if err != nil {
			return base.Result{}, err
		}
		if sc == nil || sc.GetDeletionTimestamp() != nil || field(sc, "provisioner") != provisioner {
			continue
		}
		waiting[string(o.GetUID())] = field(sc, "parameters", "pool")
		r, err := c.provision(ctx, o, sc)
		record("PVC/"+o.GetNamespace()+"/"+o.GetName(), r, err)
	}
	for i := range inventory.Items {
		pool := &inventory.Items[i]
		for key := range pool.GetAnnotations() {
			if id, ok := strings.CutPrefix(key, reservation); ok {
				r, err := c.cleanup(ctx, pool, id, waiting[id] == pool.GetName())
				record("StoragePool/"+pool.GetName()+"/"+id, r, err)
				if r.State == base.Pending {
					break
				}
			}
		}
	}
	list, err := c.api(locals).List(ctx, meta.ListOptions{})
	if err != nil {
		return base.Result{}, errors.Join(err, errors.Join(errs...))
	}
	for i := range list.Items {
		o := &list.Items[i]
		if o.GetDeletionTimestamp() != nil {
			continue
		}
		r, err := c.syncClass(ctx, o)
		record("LocalStorageClass/"+o.GetName(), r, err)
	}
	return compose.Merge(results...), errors.Join(errs...)
}
