package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
	"github.com/theking90000/chomage/runtimes/native"
)

type nativeChild struct{ native.Reconciler }

func (child *nativeChild) Reconcile(ctx context.Context) (base.Result, error) {
	config, err := resources.KubeconfigFromContext(ctx)
	if err != nil {
		return base.Result{}, err
	}
	data, err := json.Marshal(map[string][]byte{"kubeconfig": config})
	if err != nil {
		return base.Result{}, err
	}
	return child.Reconciler.Reconcile(native.WithRequest(ctx, data))
}

func main() {
	var r server.Reconciler
	defer r.Destroy()
	var child nativeChild
	defer child.Destroy()

	native.ServeFunc(func(ctx context.Context, data json.RawMessage) (base.Result, error) {
		var requested native.Reconciler
		if err := json.Unmarshal(data, &requested); err != nil || requested.Path == "" {
			return base.Result{}, errors.New("resources requires a native child command")
		}
		if child.Path == "" {
			child.Reconciler = requested
		} else if child.Path != requested.Path || !slices.Equal(child.Args, requested.Args) {
			return base.Result{}, errors.New("cannot change the child of a running resources session")
		}
		return r.Reconcile(server.WithChild(ctx, &child))
	})
}
