package native_test

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/runtimes/native"
	"github.com/theking90000/chomage/runtimes/native/testdata/probe"
)

func TestReconcile(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "probe.exe")
	if out, err := exec.Command("go", "build", "-buildvcs=false", "-o", bin, "./testdata").CombinedOutput(); err != nil {
		t.Fatalf("build probe: %v\n%s", err, out)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	r := native.New(bin)
	defer r.Destroy()
	var direct probe.Reconciler
	for range 5 { // Four passes in one process, then a failure.
		want, wantErr := direct.Reconcile(ctx)
		got, err := r.Reconcile(ctx)
		if wantErr != nil {
			if err == nil || err.Error() != wantErr.Error() || got != (base.Result{}) {
				t.Fatalf("want only error %q, got %+v, %v", wantErr, got, err)
			}
		} else if err != nil || got != want {
			t.Fatalf("want %+v, got %+v, %v", want, got, err)
		}
	}
	firstPass := func(r base.Reconciler) {
		t.Helper()
		if got, err := r.Reconcile(ctx); err != nil || got.State != base.Unknown {
			t.Fatalf("expected a fresh process, got %+v, %v", got, err)
		}
	}
	firstPass(r)
	r.Destroy()
	firstPass(r)

	waiting := native.New(bin, "wait")
	defer waiting.Destroy()
	firstPass(waiting)
	short, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	if _, err := waiting.Reconcile(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected cancellation of blocked pass, got %v", err)
	}
	firstPass(waiting)
}
