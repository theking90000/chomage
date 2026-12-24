package wasm

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/theking90000/chomage/base"
)

func TestReconcile(t *testing.T) {
	t.Setenv("CHOMAGE_TEST_HOST", "host only")
	path := filepath.Join(t.TempDir(), "reactor.wasm")
	build := exec.Command("go", "build", "-buildvcs=false", "-buildmode=c-shared", "-o", path, "./testdata")
	build.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build reactor: %v\n%s", err, out)
	}
	code, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	open := func(lifetime Lifetime) *Reconciler {
		t.Helper()
		r, err := New(ctx, code, lifetime)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { r.Close(context.Background()) })
		return r
	}
	check := func(t *testing.T, r *Reconciler, count string) base.Result {
		t.Helper()
		got, err := r.Reconcile(ctx)
		if err != nil || got != (base.Result{State: base.Converged, Message: count}) {
			t.Fatalf("expected convergence on guest pass %s, got %+v, %v", count, got, err)
		}
		return got
	}
	warm, cold := open(Warm), open(Cold)
	first := check(t, warm, "1")
	check(t, cold, "1")
	check(t, warm, "2")
	check(t, cold, "1")
	if first.Message != "1" {
		t.Fatal("result aliases guest memory")
	}

	// Inject faults into this instance only. A replacement must recover
	// with a clean counter and no fault configuration.
	for i, name := range []string{"trap", "empty", "out of bounds", "state", "UTF-8", "loop", "oversize"} {
		t.Run(name, func(t *testing.T) {
			if _, err := warm.guest.ExportedFunction("set_mode").Call(ctx, uint64(i+1)); err != nil {
				t.Fatal(err)
			}
			callCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
			defer cancel()
			got, err := warm.Reconcile(callCtx)
			if err == nil || got != (base.Result{}) {
				t.Fatalf("expected failure without a result, got %+v, %v", got, err)
			}
			if errors.Is(err, context.DeadlineExceeded) != (name == "loop") {
				t.Fatalf("unexpected error: %v", err)
			}
			check(t, warm, "1")
		})
	}
}
