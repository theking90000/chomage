package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/runner"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic"
)

// One queued wake-up covers all changes during a run. Every run reads fresh state.
func run(ctx context.Context, a updater, changes <-chan struct{}) {
	for ctx.Err() == nil {
		pass, cancel := context.WithTimeout(ctx, 10*time.Minute)
		result, err := runner.Run(pass, a)
		cancel()
		if ctx.Err() != nil {
			return
		}
		switch {
		case err != nil:
			slog.ErrorContext(ctx, "Reconciliation failed", "error", err, "message", result.Message)
		case result.State == base.Blocked:
			slog.WarnContext(ctx, "Reconciliation blocked", "message", result.Message)
		case result.State == base.Unknown:
			slog.WarnContext(ctx, "Reconciliation state unknown", "message", result.Message)
		default:
			slog.DebugContext(ctx, "Reconciliation converged", "message", result.Message)
		}
		select {
		case <-ctx.Done():
			return
		case <-changes:
		case <-time.After(time.Minute):
		}
	}
}

func (a updater) watchChanges(ctx context.Context, client dynamic.Interface) <-chan struct{} {
	changes := make(chan struct{}, 1)
	for _, resource := range []schema.GroupVersionResource{packages, repositories, images, policies} {
		var api dynamic.ResourceInterface = client.Resource(resource)
		opts := metav1.ListOptions{}
		if resource == images || resource == policies {
			api = client.Resource(resource).Namespace(a.namespace)
			opts.LabelSelector = manager + "=" + a.name
		}
		// Start from the present on reconnect. The periodic pass covers any gap.
		go wait.UntilWithContext(ctx, func(ctx context.Context) {
			if err := watchOnce(ctx, api, opts, changes); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "Watch failed", "resource", resource.Resource, "error", err)
			}
		}, 5*time.Second)
	}
	return changes
}

func watchOnce(ctx context.Context, api dynamic.ResourceInterface, opts metav1.ListOptions, changes chan<- struct{}) error {
	stream, err := api.Watch(ctx, opts)
	if err != nil {
		return err
	}
	defer stream.Stop()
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
				select {
				case changes <- struct{}{}:
				default:
				}
			}
		}
	}
}
