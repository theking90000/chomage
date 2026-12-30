package controller

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/theking90000/chomage/base"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
)

type reconcileFunc func(context.Context) (base.Result, error)

func (f reconcileFunc) Reconcile(ctx context.Context) (base.Result, error) { return f(ctx) }

func TestCoalesceDuringRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		client := fake.NewSimpleDynamicClient(runtime.NewScheme())
		stream := watch.NewRaceFreeFake()
		client.PrependWatchReactor("*", func(ktesting.Action) (bool, watch.Interface, error) {
			return true, stream, nil
		})
		config := Config{Interval: time.Minute, Timeout: time.Minute, Watches: []Watch{{Resource: schema.GroupVersionResource{Version: "v1", Resource: "pods"}}}}
		release := make(chan struct{})
		runs := 0
		root := reconcileFunc(func(ctx context.Context) (base.Result, error) {
			runs++
			if runs == 1 {
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			return base.Result{State: base.Converged}, nil
		})
		done := make(chan error, 1)
		go func() { done <- config.Run(ctx, root, client) }()
		synctest.Wait()
		for range 10 {
			stream.Modify(&unstructured.Unstructured{})
		}
		synctest.Wait()
		if runs != 1 {
			t.Fatalf("expected one active run, got %d", runs)
		}
		close(release)
		synctest.Wait()
		if runs != 2 {
			t.Fatalf("expected one follow-up, got %d total runs", runs)
		}
		cancel()
		if err := <-done; err != context.Canceled || !stream.IsStopped() {
			t.Fatalf("shutdown returned %v, stopped=%t", err, stream.IsStopped())
		}
	})
}

func TestFailedReconnectDoesNotWake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := fake.NewSimpleDynamicClient(runtime.NewScheme())
		attempts := 0
		client.PrependWatchReactor("*", func(ktesting.Action) (bool, watch.Interface, error) {
			attempts++
			if attempts%2 == 0 {
				return true, watch.NewEmptyWatch(), nil
			}
			stream := watch.NewRaceFreeFake()
			stream.Error(&metav1.Status{Status: metav1.StatusFailure, Reason: metav1.StatusReasonInternalError})
			return true, stream, nil
		})
		changes := make(chan struct{}, 1)
		config := Config{
			WakeOnReconnect: true,
			Watches:         []Watch{{Resource: schema.GroupVersionResource{Version: "v1", Resource: "pods"}}},
		}
		stop := config.Listen(t.Context(), client, changes)
		defer stop()
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if attempts < 3 || len(changes) != 0 {
			t.Fatalf("got %d attempts and %d wakeups during watch failures", attempts, len(changes))
		}
	})
}

func TestWakeAfterWatchGap(t *testing.T) {
	for _, tc := range []struct {
		name      string
		event     bool
		wantDelay time.Duration
	}{
		{"quiet stream", false, time.Second},
		{"early resource event", true, 500 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client := fake.NewSimpleDynamicClient(runtime.NewScheme())
				first, second := watch.NewRaceFreeFake(), watch.NewRaceFreeFake()
				var reconnected time.Time
				client.PrependWatchReactor("*", func(ktesting.Action) (bool, watch.Interface, error) {
					if !first.IsStopped() {
						return true, first, nil
					}
					reconnected = time.Now()
					if tc.event {
						time.AfterFunc(tc.wantDelay, func() {
							second.Modify(&unstructured.Unstructured{})
						})
					}
					return true, second, nil
				})
				changes := make(chan struct{}, 1)
				config := Config{
					WakeOnReconnect: true,
					Watches:         []Watch{{Resource: schema.GroupVersionResource{Version: "v1", Resource: "pods"}}},
				}
				stop := config.Listen(t.Context(), client, changes)
				defer stop()
				synctest.Wait()
				first.Stop()
				select {
				case <-changes:
					if delay := time.Since(reconnected); delay != tc.wantDelay {
						t.Fatalf("woke %v after reconnect, want %v", delay, tc.wantDelay)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("missed changes during watch gap would wait until periodic retry")
				}
				time.Sleep(2 * time.Second)
				if len(changes) != 0 {
					t.Fatal("duplicate reconnect wakeup")
				}
			})
		})
	}
}

func TestDeniedWatchKeepsPeriodicReconciliation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := fake.NewSimpleDynamicClient(runtime.NewScheme())
		attempts := 0
		client.PrependWatchReactor("*", func(action ktesting.Action) (bool, watch.Interface, error) {
			attempts++
			return true, nil, apierrors.NewForbidden(action.GetResource().GroupResource(), "", errors.New("denied"))
		})
		ctx, cancel := context.WithTimeout(t.Context(), 11*time.Second)
		defer cancel()
		runs := 0
		root := reconcileFunc(func(context.Context) (base.Result, error) {
			runs++
			return base.Result{State: base.Converged}, nil
		})
		config := Config{Interval: 5 * time.Second, Timeout: time.Minute, Watches: []Watch{{Resource: schema.GroupVersionResource{Version: "v1", Resource: "pods"}}}}
		err := config.Run(ctx, root, client)
		if err != context.DeadlineExceeded || runs != 3 || attempts < 2 || attempts > 5 {
			t.Fatalf("got %d runs, %d watch attempts, error %v", runs, attempts, err)
		}
	})
}
