// Command bootstrap validates an instance before discovery and reconciliation.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/editor"
	"github.com/theking90000/chomage/infrastructure/bootstrap/installation"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/bootstrap/versions"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/flux/controllers"
	"github.com/theking90000/chomage/integrations/flux/delivery"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, out, errOut io.Writer) int {
	var name string
	if len(args) > 0 {
		name = args[0]
	}
	var err error
	switch name {
	case "kubectl", "talosctl":
		return platformClient(ctx, name, args[1:], out, errOut)
	case "init":
		err = initialize(ctx, args[1:], out, errOut)
	case "create":
		err = editor.Edit(ctx, args[1:], out)
	case "export":
		err = exportConfig(ctx, args[1:], out)
	case "watch":
		switch {
		case len(args) == 5 && args[1] == "relays" && args[3] == "--probe-namespace" && coreapi.Name(args[4]):
			err = watchRelays(ctx, args[2], args[4], out)
		case len(args) >= 2 && args[1] == "wireguard":
			err = watchWireGuard(ctx, args[2:], out)
		default:
			err = errors.New("use chomage watch relays <network> --probe-namespace <namespace> or chomage watch wireguard <interface> <export-file>")
		}
	case "recovery":
		err = recoverProfile(ctx, args[1:], out)
	default:
		return runReconciliation(ctx, args, out, errOut)
	}
	if err != nil {
		fmt.Fprintln(errOut, "Stopped,", err)
		return 1
	}
	return 0
}

func validateSchemas(desired instance.Config, path string) error {
	files, err := resources.ReadFiles(path)
	if err != nil {
		return fmt.Errorf("reading local schemas, %w", err)
	}
	var definitions []string
	for _, file := range files.Names() {
		definitions = append(definitions, string(files[file]))
	}
	selected, err := distribution.Catalog().Extend(map[string][]string{"local": definitions})
	if err != nil {
		return err
	}
	return desired.ValidateExternal(selected)
}

func runReconciliation(ctx context.Context, args []string, out, errOut io.Writer) int {
	cmd := command{out: out, errOut: errOut}
	if err := cmd.parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 1
	}
	cmd.start = time.Now()
	defer cmd.step("Finished")
	cmd.step("Reading and validating YAML resources")
	files, err := resources.ReadFiles(cmd.path)
	var desired instance.Config
	if err == nil {
		if cmd.fixture != "" {
			desired, err = instance.Compile(files)
		} else {
			desired, err = instance.Draft(files)
		}
	}
	if err == nil && cmd.schemas != "" {
		err = validateSchemas(desired, cmd.schemas)
	}
	if err != nil {
		fmt.Fprintln(errOut, "Configuration rejected,", err)
		return 1
	}
	keys, err := instance.Keys(files)
	if err != nil {
		fmt.Fprintln(errOut, "Invalid Key resources,", err)
		return 1
	}
	draft := desired.GitOps != nil && len(desired.ControlPlanes()) == 0
	if cmd.validate {
		return cmd.printValidation(desired, draft)
	}
	if cmd.fixture == "" {
		info, err := os.Stat(cmd.path)
		if err != nil || !info.IsDir() {
			fmt.Fprintln(errOut, "Use the complete private instance directory for live access.")
			return 1
		}
		if desired.GitOps != nil {
			if err := versions.Check(desired.Cluster); err != nil {
				return printNeed(out, cmd.json, err.Error(), false)
			}
			if err := desired.DeliveryPrerequisites(); err != nil {
				return printNeed(out, cmd.json, err.Error(), false)
			}
		}
		if draft {
			return draftPlan(keys, out, errOut, cmd.json)
		}
	}
	timeout := 15 * time.Minute
	if !cmd.planOnly && desired.GitOps != nil {
		timeout = time.Hour
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if cmd.fixture != "" {
		return cmd.simulate(ctx, desired)
	}
	return cmd.runLive(ctx, desired, keys)
}

// Keep the published declarations separate from the authenticated runtime view.
func (cmd command) reconcile(ctx context.Context, live liveSession, base instance.Config) int {
	opts := installation.Options{PlanOnly: cmd.planOnly, Replace: cmd.replace, Progress: cmd.errOut, Step: cmd.step}
	pair := live.profile.Clients()
	c, err := installation.Reconcile(ctx, live.source, base, pair, live.profile, opts)
	if err != nil {
		var need installation.Need
		if errors.As(err, &need) && cmd.planOnly {
			return printNeed(cmd.out, cmd.json, need.Description, true)
		}
		return cmd.diagnose(ctx, base, pair, err)
	}
	access, err := observe.WithProfiles(c, pair)
	if err != nil {
		return cmd.stopped(err)
	}
	cmd.step("Checking Talos, etcd, Kubernetes and Flux health")
	d, err := access.Live(ctx, c)
	if err != nil {
		return cmd.stopped(err)
	}
	p := compare(c, d)

	// Network changes must be confirmed on the hosts before tuning the cluster.
	cmd.detail("Checking managed networks and API ingress")
	d, p, err = live.reconcileNetwork(ctx, c, access, d, p, opts)
	if err != nil {
		return cmd.stopped(err)
	}
	if controllerCandidate(c, d, p) {
		dns, err := readDNS(ctx, access.Kubernetes)
		if err != nil {
			return cmd.stopped(err)
		}
		targets := memoryTargets(c, d)
		if cmd.planOnly {
			planMemory(&p, targets, dns)
		} else if len(targets) > 0 || dns.action() != "" {
			d, err = live.applyMemory(ctx, c, access, d, targets, dns, cmd.step)
			if err != nil {
				return cmd.stopped(err)
			}
			p = compare(c, d)
		}
	}

	// Pending memory changes or a failed health check block Flux installation.
	var installed *controllers.Result
	// When Flux itself needs installation or repair, a plan can end before
	// GitOps delivery. Check the release before proposing or applying Flux.
	if controllerCandidate(c, d, p) && !p.Converged() {
		auth, err := live.profile.RegistryAuth(c)
		if err != nil {
			return cmd.stopped(err)
		}
		if err := live.bundle.Check(ctx, c, auth, live.source.Verify, cmd.step); err != nil {
			p.Block("gitops", delivery.BlockerCode(err), err.Error())
		}
	}
	if controllerCandidate(c, d, p) {
		d, p, installed = live.reconcileControllers(ctx, cmd, c, access, d, p)
	}
	checkInterruption(ctx, &p)
	var delivered *delivery.Result
	if c.GitOps != nil && p.Converged() {
		delivered, err = live.deliver(ctx, cmd, c, access, d.State, &p)
		if err != nil {
			return cmd.stopped(err)
		}
	}
	mode := "reconcile"
	if cmd.planOnly {
		mode = "live plan"
	}
	r := summarize(c, d.State, p, mode)
	r.Controllers, r.Delivery = installed, delivered
	return cmd.report(r)
}

func checkInterruption(ctx context.Context, p *reconcile.Plan) {
	if ctx.Err() != nil {
		p.Block("instance", "interrupted", "observation interrupted, run chomage again")
	}
}
