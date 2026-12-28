package main

import (
	"context"
	"encoding/json"
	"flag"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/git"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/runtimes/native"
)

func main() {
	var source git.Reconciler
	flag.StringVar(&source.Dir, "dir", ".", "local Git repository")
	flag.StringVar(&source.Commit, "commit", "HEAD", "commit hash or Git reference")
	flag.Parse()
	native.ServeFunc(func(ctx context.Context, data json.RawMessage) (base.Result, error) {
		var request struct {
			Kubeconfig []byte `json:"kubeconfig"`
		}
		if err := json.Unmarshal(data, &request); err != nil {
			return base.Result{}, err
		}
		return source.Reconcile(resources.WithKubeconfig(ctx, request.Kubeconfig))
	})
}
