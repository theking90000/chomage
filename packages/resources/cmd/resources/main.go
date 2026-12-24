package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/resources/server"
	"github.com/theking90000/chomage/runtimes/native"
)

func main() {
	var r server.Reconciler
	defer r.Destroy()
	var child native.Reconciler
	defer child.Destroy()

	native.ServeFunc(func(ctx context.Context, data json.RawMessage) (base.Result, error) {
		var requested native.Reconciler
		if err := json.Unmarshal(data, &requested); err != nil || requested.Path == "" {
			return base.Result{}, errors.New("resources requires a native child command")
		}
		if child.Path == "" {
			child = requested
		} else if child.Path != requested.Path || !slices.Equal(child.Args, requested.Args) {
			return base.Result{}, errors.New("cannot change the child of a running resources session")
		}
		return r.Reconcile(base.WithEnvironment(ctx, &child))
	})
}
