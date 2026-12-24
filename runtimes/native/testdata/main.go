package main

import (
	"context"
	"encoding/json"
	"os"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/runtimes/native"
	"github.com/theking90000/chomage/runtimes/native/testdata/probe"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "forward" {
		child := native.New(os.Args[0], "environment")
		defer child.Destroy()
		native.Serve(child)
		return
	}
	if len(os.Args) < 2 || os.Args[1] == "wait" {
		native.Serve(&probe.Reconciler{})
		return
	}
	r := &probe.Reconciler{Required: os.Args[1] == "required"}
	native.ServeFunc(func(ctx context.Context, data json.RawMessage) (base.Result, error) {
		var env *probe.Environment
		if err := json.Unmarshal(data, &env); err != nil {
			return base.Result{}, err
		}
		if env != nil {
			ctx = base.WithEnvironment(ctx, *env)
		}
		return r.Reconcile(ctx)
	})
}
