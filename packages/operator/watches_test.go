package operator

import (
	"context"
	"errors"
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
	"github.com/theking90000/chomage/packages/election"
)

type pass func(context.Context)

func (p pass) Reconcile(ctx context.Context) (base.Result, error) {
	p(ctx)
	return base.Result{State: base.Converged}, ctx.Err()
}

func TestFirewallTimeoutStillRunsStorage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		firewallDone, storageRan := false, false
		writers, config := talosWriters(pass(func(ctx context.Context) {
			<-ctx.Done()
		}), pass(func(ctx context.Context) {
			if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) != writerTimeout {
				t.Fatal("policy pass consumed the rule writer budget")
			}
			<-ctx.Done()
			firewallDone = true
		}), pass(func(ctx context.Context) {
			if !firewallDone {
				t.Fatal("storage overlapped firewall")
			}
			deadline, ok := ctx.Deadline()
			if !ok || time.Until(deadline) != writerTimeout {
				t.Fatalf("storage budget after firewall timeout: %v", time.Until(deadline))
			}
			storageRan = true
		}))
		ctx, cancel := context.WithTimeout(t.Context(), config.Timeout)
		defer cancel()
		_, err := writers.Reconcile(ctx)
		if !errors.Is(err, context.DeadlineExceeded) || !storageRan || ctx.Err() != nil {
			t.Fatalf("storage ran=%t, pass error=%v, parent error=%v", storageRan, err, ctx.Err())
		}
	})
}

func TestTalosLeaderWatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		client := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
		poolStream, machineStream := watch.NewRaceFreeFake(), watch.NewRaceFreeFake()
		policyStream, podStream := watch.NewRaceFreeFake(), watch.NewRaceFreeFake()
		ruleStream, nodeStream := watch.NewRaceFreeFake(), watch.NewRaceFreeFake()
		client.PrependWatchReactor("*", func(action ktesting.Action) (bool, watch.Interface, error) {
			switch action.GetResource().Resource {
			case "pods":
				return true, podStream, nil
			case "firewallpolicies":
				return true, policyStream, nil
			case "machines":
				return true, machineStream, nil
			case "storagepools":
				return true, poolStream, nil
			case "firewallrules":
				return true, ruleStream, nil
			}
			if action.GetResource().Resource != "nodes" {
				t.Errorf("unexpected watch %v", action.GetResource())
			}
			return true, nodeStream, nil
		})
		runs := 0
		leases := fake.NewSimpleClientset().CoordinationV1()
		_, config := TalosWriters()
		if err := election.Start(ctx, leases, "system", "writers", func(term context.Context) {
			_ = config.Run(term, pass(func(context.Context) { runs++ }), client)
		}); err != nil {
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
		pool := &unstructured.Unstructured{}
		pool.SetUID("pool")
		pool.SetGeneration(1)
		poolStream.Add(pool.DeepCopy())
		check(6)
		pool.Object["status"] = map[string]any{"ready": true}
		poolStream.Modify(pool.DeepCopy())
		check(6)
		pool.SetGeneration(2)
		poolStream.Modify(pool.DeepCopy())
		check(7)
		pool.SetFinalizers([]string{"storage.chomage.dev/mount"})
		poolStream.Modify(pool.DeepCopy())
		check(8)
		pool.SetDeletionTimestamp(&now)
		poolStream.Modify(pool.DeepCopy())
		check(9)
		machine := &unstructured.Unstructured{}
		machine.SetUID("machine")
		machineStream.Add(machine.DeepCopy())
		check(10)
		machine.SetDeletionTimestamp(&now)
		machineStream.Modify(machine.DeepCopy())
		check(11)
		node.SetLabels(map[string]string{"group": "app"})
		nodeStream.Modify(node.DeepCopy())
		check(12)
		policyStream.Add(rule.DeepCopy())
		check(13)
		pod := &unstructured.Unstructured{}
		pod.SetUID("pod")
		podStream.Add(pod.DeepCopy())
		check(14)
		pod.Object["status"] = map[string]any{"podIPs": []any{map[string]any{"ip": "10.0.0.1"}}}
		podStream.Modify(pod.DeepCopy())
		check(15)
		// Disk state can change without a Kubernetes event.
		time.Sleep(30 * time.Second)
		check(16)
		cancel()
		synctest.Wait()
		if !policyStream.IsStopped() || !podStream.IsStopped() || !poolStream.IsStopped() || !machineStream.IsStopped() || !ruleStream.IsStopped() || !nodeStream.IsStopped() {
			t.Fatal("streams outlived leader")
		}
	})
}
