// Package controller wakes periodic reconcilers in Kubernetes-native applications.
// Watches are hints. Each reconciliation must read current state independently.
package controller

import (
	"context"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/runner"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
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
	// WakeOnReconnect requests a fresh observation after a gap in a stream.
	WakeOnReconnect bool
}

type Watch struct {
	Resource      schema.GroupVersionResource
	Namespace     string
	LabelSelector string
	FieldSelector string
	// Revision selects the non-sensitive fields that matter for modifications.
	// Use instead of GenerationOnly for dependencies such as Node addresses.
	Revision func(*unstructured.Unstructured) string
	// IgnoreEmptyRevision filters out objects whose Revision returns "".
	// Leaving the selection wakes once, like a deletion.
	IgnoreEmptyRevision bool
	// GenerationOnly suppresses repeated modifications at the same generation.
	// The first observation on each connection always wakes the reconciler.
	GenerationOnly bool
}

// Run starts immediately and waits at most Interval between runs. Events
// during a run coalesce into one follow-up, even across different watches.
func (c Config) Run(ctx context.Context, root base.Reconciler, watches dynamic.Interface) error {
	changes := make(chan struct{}, 1)
	stop := c.Listen(ctx, watches, changes)
	defer stop()
	return runner.RunWithWakeup(ctx, root, c.Interval, c.Timeout, changes)
}

// Listen coalesces resource changes into a caller-owned buffered channel.
// Stop cancels and joins all streams before their client can be released.
func (c Config) Listen(ctx context.Context, client dynamic.Interface, changes chan<- struct{}) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var group sync.WaitGroup
	for _, w := range c.Watches {
		group.Go(func() { w.listen(ctx, client, changes, c.WakeOnReconnect) })
	}
	return func() {
		cancel()
		group.Wait()
	}
}

func (w Watch) listen(ctx context.Context, client dynamic.Interface, changes chan<- struct{}, wakeOnReconnect bool) {
	api := client.Resource(w.Resource).Namespace(w.Namespace)
	retry := wait.Backoff{Duration: time.Second, Factor: 2, Steps: 6, Cap: time.Minute, Jitter: 0.2}
	delay := retry
	reconnecting := false
	for ctx.Err() == nil {
		start := time.Now()
		err := w.watchOnce(ctx, api, changes, reconnecting)
		reconnecting = wakeOnReconnect
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			// Watch errors may contain response bodies, including credentials.
			slog.WarnContext(ctx, "Watch failed", "resource", w.Resource.String(), "namespace", w.Namespace, "reason", apierrors.ReasonForError(err))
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

func (w Watch) watchOnce(ctx context.Context, api dynamic.ResourceInterface, changes chan<- struct{}, reconnecting bool) error {
	stream, err := api.Watch(ctx, metav1.ListOptions{LabelSelector: w.LabelSelector, FieldSelector: w.FieldSelector})
	if err != nil {
		return err
	}
	defer stream.Stop()
	// A watch can open and immediately fail. Give a quiet stream a second
	// before re-reading state missed during the gap. A change covers it too.
	var reconnect <-chan time.Time
	if reconnecting {
		reconnect = time.After(time.Second)
	}
	revisions := make(map[types.UID]string)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-reconnect:
			reconnect = nil
			notify(changes)
		case event, ok := <-stream.ResultChan():
			if !ok {
				return nil
			}
			switch event.Type {
			case watch.Error:
				return apierrors.FromObject(event.Object)
			case watch.Added, watch.Modified, watch.Deleted:
				if !w.changed(event, revisions) {
					continue
				}
				reconnect = nil
				notify(changes)
			}
		}
	}
}

func notify(changes chan<- struct{}) {
	select {
	case changes <- struct{}{}:
	default:
	}
}

// Remember only the selected revision for this connection. The first
// matching observation after reconnect always wakes the reconciler.
func (w Watch) changed(event watch.Event, revisions map[types.UID]string) bool {
	if !w.GenerationOnly && w.Revision == nil {
		return true
	}
	obj, ok := event.Object.(*unstructured.Unstructured)
	if !ok {
		return true
	}
	id := obj.GetUID()
	old, seen := revisions[id]
	var revision string
	if w.Revision != nil {
		revision = w.Revision(obj)
	} else {
		revision = strconv.FormatInt(obj.GetGeneration(), 10)
	}
	if w.IgnoreEmptyRevision && revision == "" {
		delete(revisions, id)
		return seen
	}
	if event.Type == watch.Deleted {
		delete(revisions, id)
		return true
	}
	if id == "" {
		return true
	}
	revisions[id] = revision
	return event.Type == watch.Added || !seen || old != revision
}
