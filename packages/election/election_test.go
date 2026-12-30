package election

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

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
func TestLeaderRollout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		leases := fake.NewSimpleClientset().CoordinationV1()
		old, stop := context.WithCancel(t.Context())
		defer stop()
		writing := make(chan struct{})
		drained := make(chan struct{})
		cleanup := make(chan struct{})
		launch := func(ctx context.Context, work pass) {
			t.Helper()
			if err := Start(ctx, leases, "system", "writers", work); err != nil {
				t.Fatal(err)
			}
		}
		launch(old, func(ctx context.Context) {
			close(writing)
			<-ctx.Done()
			close(drained)
		})
		<-writing
		if _, err := leases.Leases("system").Get(t.Context(), "writers", metav1.GetOptions{}); err != nil {
			t.Fatalf("expected the caller-selected lease: %v", err)
		}
		launch(t.Context(), func(ctx context.Context) {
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

func TestLeaderWorkCannotStarveOtherReconcilers(t *testing.T) {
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
		if err := Start(t.Context(), leases, "system", "writers", func(term context.Context) { _ = runner.RunContinuously(term, stalled, 30*time.Second, time.Minute) }); err != nil {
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
			t.Fatalf("main rounds=%d, writer timeouts=%d", rounds, expired)
		}
	})
}
