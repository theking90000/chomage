// Command git-publish runs a Git reconciler as a native Resources child.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"

	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/git"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/runtimes/native"
)

func main() {
	var source git.Reconciler
	flag.StringVar(&source.Name, "name", "", "stable publisher name")
	flag.StringVar(&source.URL, "repo", "", "HTTPS URL or absolute Git repository path")
	flag.StringVar(&source.Branch, "branch", "", "branch to read")
	flag.StringVar(&source.Directory, "dir", ".", "declarations directory within the commit")
	authFile := flag.String("auth-file", "", "mounted JSON file with HTTPS username and password")
	flag.Parse()

	native.ServeFunc(func(ctx context.Context, data json.RawMessage) (base.Result, error) {
		var env resources.Environment
		if json.Unmarshal(data, &env) != nil || len(env.Kubeconfig) == 0 {
			return base.Result{}, errors.New("expected a Resources environment")
		}
		if *authFile != "" {
			raw, err := os.ReadFile(*authFile)
			defer clear(raw)
			var auth githttp.BasicAuth
			if err != nil || json.Unmarshal(raw, &auth) != nil || auth.Username == "" || auth.Password == "" {
				return base.Result{}, errors.New("cannot load Git HTTPS credentials")
			}
			source.Auth = &auth
			defer func() { source.Auth = nil }()
		}
		return source.Reconcile(base.WithEnvironment(ctx, env))
	})
}
