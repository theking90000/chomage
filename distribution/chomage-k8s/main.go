package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/theking90000/chomage/base"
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

	children := compose.Group{
		timed{"chart.resources", chart.Resources()},
		timed{"git-sync.resources", gitsync.Resources()},
		timed{"machine", machine.New()},
		timed{"credentials", credentials.New()},
		timed{"etcd", etcd.New()},
		timed{"kubernetes", kubernetes.New()},
		timed{"talos", talos.New()},
		// A failed or partial publication cannot establish the voter set.
		compose.Sequential{timed{"git", source}, timed{"identity", identity.New(compose.Group{
			timed{"network", network.New()},
			timed{"talos-enrollment", talosenrollment.New()},
			timed{"flux", flux.New()},
			timed{"chart.publish", chart.Publish()},
			timed{"git-sync.publish", gitsync.Publish()},
			timed{"chart", chart.New()},
			timed{"secrets", secrets.New()},
		})}},
	}
	var root server.Reconciler
	defer root.Destroy()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	ctx, closeClients := network.WithClients(ctx)
	defer closeClients()
	result, err := runner.RunUntilSettled(server.WithChild(ctx, children), timed{"round", &root}, 5*time.Second)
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

type timed struct {
	name  string
	child base.Reconciler
}

func (t timed) Reconcile(ctx context.Context) (base.Result, error) {
	slog.DebugContext(ctx, "Reconciliation started", "component", t.name)
	start := time.Now()
	result, err := t.child.Reconcile(ctx)
	state := map[base.State]string{
		base.Unknown: "Unknown", base.Pending: "Pending",
		base.Blocked: "Blocked", base.Converged: "Converged",
	}[result.State]
	if err != nil {
		state = "Error"
	}
	slog.DebugContext(ctx, "Reconciliation finished", "component", t.name, "duration", time.Since(start), "state", state)
	return result, err
}
