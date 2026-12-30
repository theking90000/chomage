package firewall

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/runner"
)

type pass func(context.Context)

func (p pass) Reconcile(ctx context.Context) (base.Result, error) {
	p(ctx)
	return base.Result{State: base.Converged}, ctx.Err()
}

// An old pod can be between the last configuration read and Apply when
// its replacement sees a deletion. Cleanup must wait for the writer.
func TestFirewallRollout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		leases := fake.NewSimpleClientset().CoordinationV1()
		old, stop := context.WithCancel(t.Context())
		defer stop()
		writing := make(chan struct{})
		drained := make(chan struct{})
		cleanup := make(chan struct{})
		start := func(ctx context.Context, work pass) {
			t.Helper()
			if err := Start(ctx, leases, work); err != nil {
				t.Fatal(err)
			}
		}
		start(old, func(ctx context.Context) {
			close(writing)
			<-ctx.Done()
			close(drained)
		})
		<-writing
		start(t.Context(), func(ctx context.Context) {
			select {
			case <-drained:
			default:
				t.Error("released finalizer during an active write")
			}
			close(cleanup)
			<-ctx.Done()
		})
		time.Sleep(50 * time.Second)
		select {
		case <-cleanup:
			t.Fatal("two operators reconciled concurrently")
		default:
		}
		stop()
		select {
		case <-cleanup:
		case <-time.After(time.Minute):
			t.Fatal("replacement never acquired the lease")
		}
	})
}

func TestFirewallCannotStarveOperator(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		leases := fake.NewSimpleClientset().CoordinationV1()
		rounds, expired := 0, 0
		root := pass(func(ctx context.Context) { rounds++ })
		stalled := pass(func(ctx context.Context) {
			<-ctx.Done()
			if ctx.Err() == context.DeadlineExceeded {
				expired++
			}
		})
		if err := Start(t.Context(), leases, stalled); err != nil {
			t.Fatal(err)
		}
		go func() {
			if err := runner.RunContinuously(t.Context(), root, 30*time.Second, 5*time.Minute); err != nil && t.Context().Err() == nil {
				t.Error(err)
			}
		}()
		time.Sleep(65 * time.Second)
		synctest.Wait()
		if rounds != 3 || expired != 1 {
			t.Fatalf("main rounds=%d, firewall timeouts=%d", rounds, expired)
		}
	})
}

func TestLeaderWakesOnRuleDeletionAndAddressChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		client := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
		ruleStream, nodeStream := watch.NewRaceFreeFake(), watch.NewRaceFreeFake()
		client.PrependWatchReactor("*", func(action ktesting.Action) (bool, watch.Interface, error) {
			if action.GetResource() == rules {
				return true, ruleStream, nil
			}
			return true, nodeStream, nil
		})
		runs := 0
		leases := fake.NewSimpleClientset().CoordinationV1()
		if err := StartWithWatches(ctx, leases, pass(func(context.Context) { runs++ }), client); err != nil {
			t.Fatal(err)
		}
		check := func(want int) {
			t.Helper()
			synctest.Wait()
			if runs != want {
				t.Fatalf("got %d runs, want %d", runs, want)
			}
		}
		check(1)
		rule := &unstructured.Unstructured{}
		rule.SetUID("rule")
		rule.SetGeneration(1)
		ruleStream.Add(rule.DeepCopy())
		check(2)
		rule.Object["status"] = map[string]any{"ready": true}
		ruleStream.Modify(rule.DeepCopy())
		check(2)
		now := metav1.Now()
		rule.SetDeletionTimestamp(&now)
		ruleStream.Modify(rule.DeepCopy())
		check(3)
		node := &unstructured.Unstructured{}
		node.SetUID("node")
		update := func(ip string) {
			node.Object["status"] = map[string]any{"addresses": []any{map[string]any{"type": "InternalIP", "address": ip}}}
			nodeStream.Modify(node.DeepCopy())
		}
		update("192.0.2.1")
		check(4)
		update("192.0.2.1")
		check(4)
		update("192.0.2.2")
		check(5)
		cancel()
		synctest.Wait()
		if !ruleStream.IsStopped() || !nodeStream.IsStopped() {
			t.Fatal("streams outlived leader")
		}
	})
}
