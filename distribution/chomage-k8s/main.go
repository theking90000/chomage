package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/bootstrap"
	"github.com/theking90000/chomage/packages/chart"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/etcd"
	"github.com/theking90000/chomage/packages/flux"
	"github.com/theking90000/chomage/packages/git"
	gitsync "github.com/theking90000/chomage/packages/git-sync"
	"github.com/theking90000/chomage/packages/identity"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/machine"
	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/resources/server"
	"github.com/theking90000/chomage/packages/secrets"
	"github.com/theking90000/chomage/packages/storagepool"
	"github.com/theking90000/chomage/packages/talos"
	"github.com/theking90000/chomage/packages/talosenrollment"
	"github.com/theking90000/chomage/runner"
)

func main() { os.Exit(run()) }

func run() int {
	var source git.Reconciler
	flag.StringVar(&source.Dir, "dir", ".", "local Git repository")
	flag.StringVar(&source.Commit, "commit", "HEAD", "commit hash or Git reference")
	verbose := flag.Bool("v", false, "enable debug logs")
	flag.Parse()
	if *verbose {
		slog.SetLogLoggerLevel(slog.LevelDebug)
	}

	target := &bootstrap.Target{
		Changes: make(chan struct{}, 1),
		Child: compose.Group{
			network.New(),
			talosenrollment.New(),
			flux.New(),
			chart.Publish(),
			gitsync.Publish(),
			chart.New(),
			secrets.New(),
		},
	}
	children := compose.Group{
		chart.Resources(),
		gitsync.Resources(),
		machine.New(),
		storagepool.Resources(),
		credentials.New(),
		etcd.New(),
		kubernetes.New(),
		talos.New(),
		// A failed or partial publication cannot establish the voter set.
		compose.Sequential{source, identity.New(target)},
	}
	root := bootstrap.Root{Target: target}
	defer root.Destroy()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	ctx, closeClients := network.WithClients(ctx)
	defer closeClients()
	defer target.Stop()
	result, err := runner.RunUntilSettledWithWakeup(server.WithChild(ctx, children), &root, 5*time.Second, target.Changes)
	if err != nil {
		fmt.Fprintln(os.Stderr, err, result.Message)
		return 1
	}
	if result.State != base.Converged {
		fmt.Fprintln(os.Stderr, result.Message)
		return 2
	}
	fmt.Println("Converged")
	return 0
}
