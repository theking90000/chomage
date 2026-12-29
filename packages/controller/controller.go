// Package controller wakes periodic reconcilers in Kubernetes-native applications.
// Watches are hints. Each reconciliation must read current state independently.
package controller

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/runner"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

// InCluster returns a bounded request client and a separate long-lived watch client.
func InCluster(requestTimeout time.Duration) (client, watches dynamic.Interface, err error) {
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return nil, nil, err
	}
	watches, err = dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, nil, err
	}
	cfg.Timeout = requestTimeout
	client, err = dynamic.NewForConfig(cfg)
	return client, watches, err
}

type Config struct {
	Interval time.Duration
	Timeout  time.Duration
	Watches  []Watch
}

type Watch struct {
	Resource      schema.GroupVersionResource
	Namespace     string
	LabelSelector string
	// GenerationOnly suppresses repeated modifications at the same generation.
	// The first observation on each connection always wakes the reconciler.
	GenerationOnly bool
}

// Run starts immediately and waits at most Interval between runs. Events
// during a run coalesce into one follow-up, even across different watches.
func (c Config) Run(ctx context.Context, root base.Reconciler, watches dynamic.Interface) error {
	ctx, cancel := context.WithCancel(ctx)
	changes := make(chan struct{}, 1)
	var group sync.WaitGroup
	for _, w := range c.Watches {
		group.Go(func() { w.listen(ctx, watches, changes) })
	}
	err := runner.RunWithWakeup(ctx, root, c.Interval, c.Timeout, changes)
	cancel()
	group.Wait()
	return err
}

func (w Watch) listen(ctx context.Context, client dynamic.Interface, changes chan<- struct{}) {
	api := client.Resource(w.Resource).Namespace(w.Namespace)
	retry := wait.Backoff{Duration: time.Second, Factor: 2, Steps: 6, Cap: time.Minute, Jitter: 0.2}
	delay := retry
	for ctx.Err() == nil {
		start := time.Now()
		err := w.watchOnce(ctx, api, changes)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			slog.WarnContext(ctx, "Watch failed", "resource", w.Resource.Resource, "error", err)
		}
		if time.Since(start) >= time.Minute {
			delay = retry
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay.Step()):
		}
	}
}

func (w Watch) watchOnce(ctx context.Context, api dynamic.ResourceInterface, changes chan<- struct{}) error {
	stream, err := api.Watch(ctx, metav1.ListOptions{LabelSelector: w.LabelSelector})
	if err != nil {
		return err
	}
	defer stream.Stop()
	generations := make(generationMap)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case event, ok := <-stream.ResultChan():
			if !ok {
				return nil
			}
			switch event.Type {
			case watch.Error:
				return apierrors.FromObject(event.Object)
			case watch.Added, watch.Modified, watch.Deleted:
				if w.GenerationOnly && !generations.changed(event) {
					continue
				}
				select {
				case changes <- struct{}{}:
				default:
				}
			}
		}
	}
}

// Keep only generation numbers for this stream. On reconnect the first
// modification of each object is sufficient reason to read current state.
type generationMap map[types.UID]int64

func (m generationMap) changed(event watch.Event) bool {
	obj, ok := event.Object.(metav1.Object)
	if !ok || obj.GetUID() == "" {
		return true
	}
	id := obj.GetUID()
	if event.Type == watch.Deleted {
		delete(m, id)
		return true
	}
	old, seen := m[id]
	m[id] = obj.GetGeneration()
	return event.Type == watch.Added || !seen || old != obj.GetGeneration()
}
