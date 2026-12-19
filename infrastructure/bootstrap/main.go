// Command bootstrap validates an instance before discovery and reconciliation.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/theking90000/chomage/applications/flux"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/installation"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/infrastructure/networking/operator"
	"github.com/theking90000/chomage/integrations/flux/controllers"
	"github.com/theking90000/chomage/integrations/flux/delivery"
	"github.com/theking90000/chomage/integrations/gitaccess"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, out, errOut io.Writer) int {
	if len(args) > 0 && (args[0] == "kubectl" || args[0] == "talosctl") {
		return platformClient(ctx, args[0], args[1:], out, errOut)
	}
	if len(args) > 0 && (args[0] == "init" || args[0] == "create" || args[0] == "export" || args[0] == "recovery") {
		var err error
		switch args[0] {
		case "init":
			err = initialize(ctx, args[1:], out, errOut)
		case "create":
			err = installation.Edit(ctx, args[1:], out)
		case "export":
			err = exportWireGuard(ctx, args[1:], out)
		case "recovery":
			err = recoverProfile(ctx, args[1:], out)
		}
		if err != nil {
			fmt.Fprintln(errOut, "Stopped,", err)
			return 1
		}
		return 0
	}
	fs := flag.NewFlagSet("chomage", flag.ContinueOnError)
	fs.SetOutput(errOut)
	fs.Usage = func() {
		fmt.Fprintln(errOut, "Usage\n  chomage init [directory] [options]\n  chomage create machine|network|networkmember|clustermember|clusteraccess|registry\n  chomage [options]\n  chomage kubectl <args...>\n  chomage talosctl <args...>\n  chomage export wireguard <member>\n  chomage recovery check\n\nReconciliation reads committed main and never writes to Git.\nSet CHOMAGE_PASSPHRASE to skip password entry.\nUse init --help or create --help for details.")
		fs.PrintDefaults()
	}
	path := fs.String("config", ".", "instance directory or individual YAML stream for offline use")
	fixture := fs.String("offline", "", "synthetic JSON observation, no network or writes")
	validate := fs.Bool("validate", false, "validate without credentials or network access")
	planOnly := fs.Bool("plan", false, "observe and plan without publishing or applying changes")
	verbose := fs.Bool("v", false, "show reconciliation steps and elapsed time on stderr")
	debug := fs.Bool("vv", false, "also show individual resources, verification steps and Kubernetes HTTP counts")
	machineReadable := fs.Bool("json", false, "JSON report without hardware identifiers")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 1
	}
	if fs.NArg() != 0 || *validate && *fixture != "" || *planOnly && (*validate || *fixture != "") {
		fmt.Fprintln(errOut, "incompatible options or unexpected argument")
		return 1
	}
	start := time.Now()
	step := func(label string) {
		if *verbose || *debug {
			fmt.Fprintf(errOut, "[%8.3fs] %s\n", time.Since(start).Seconds(), label)
		}
	}
	detail := func(label string) {
		if *debug {
			step(label)
		}
	}
	defer step("Finished")
	step("Reading and validating YAML resources")
	files, err := intent.ReadFiles(*path)
	var desired intent.Config
	if err == nil {
		if *fixture != "" {
			desired, err = files.Compile()
		} else {
			desired, err = files.Draft()
		}
	}
	if err == nil {
		err = flux.CheckRepositoryClient(desired)
	}
	if err != nil {
		fmt.Fprintln(errOut, "Configuration rejected,", err)
		return 1
	}
	keys, err := files.Keys()
	if err != nil {
		fmt.Fprintln(errOut, "Invalid Key resources,", err)
		return 1
	}
	draft := desired.GitOps != nil && len(desired.ControlPlanes()) == 0
	if *validate {
		if *machineReadable {
			if draft {
				fmt.Fprintln(out, `{"valid":true,"draft":true,"ready":false}`)
			} else {
				fmt.Fprintln(out, `{"valid":true}`)
			}
		} else {
			fmt.Fprintf(out, "Valid configuration · %d machine(s)\n", len(desired.Machines))
		}
		return 0
	}
	if *fixture == "" {
		info, e := os.Stat(*path)
		if e != nil || !info.IsDir() {
			fmt.Fprintln(errOut, "Use the complete private instance directory for live access.")
			return 1
		}
	}
	if *fixture == "" && draft {
		return draftPlan(keys, out, errOut, *machineReadable)
	}
	timeout := 15 * time.Minute
	if !*planOnly && desired.GitOps != nil {
		timeout = time.Hour
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if *debug && *fixture == "" {
		var counts observe.HTTPCounts
		ctx = counts.WithContext(ctx)
		defer func() { detail(counts.String()) }()
	}
	var d observe.Discovery
	var p reconcile.Plan
	var installed *controllers.Result
	var dir string
	var session *profile.Session
	var access observe.Access
	var source installation.Source
	// The source remains bound to the validated declarations. Native clients
	// receive only the separate projection of authenticated members.
	var c intent.Config
	mode := "read only"
	if *fixture != "" {
		c = desired
		mode = "offline simulation"
		step("Comparing offline observations")
		d.State, err = offline(*fixture)
		p = compare(c, d)
	} else {
		if keys == nil || desired.GitOps == nil {
			fmt.Fprintln(errOut, "Missing the encrypted Key resources. Use the complete private checkout.")
			return 1
		}
		detail("Checking the local Git checkout")
		repo, e := gitaccess.OpenCheckout(ctx, *path, desired)
		if e != nil {
			fmt.Fprintln(errOut, "Reconciliation requires a clean main checkout. Commit and push your edits.", e)
			return 1
		}
		step("Unlocking and verifying encrypted keys")
		session, err = profile.OpenDesired(ctx, *path, desired)
		if err != nil {
			fmt.Fprintln(errOut, "Cannot unlock the instance,", err)
			return 1
		}
		defer session.Close()
		opts := installation.Options{PlanOnly: *planOnly, Progress: errOut, Step: step}
		detail("Preparing Talos and Kubernetes credentials")
		var base intent.Config
		base, err = session.Bootstrap(ctx)
		if err == nil {
			dir, err = session.Runtime()
		}
		if err != nil {
			fmt.Fprintln(errOut, "Stopped,", err)
			return 1
		}
		source = installation.FromCheckout(repo, desired, dir)
		var stop func()
		if base.Tunnel != nil {
			detail("Opening the WireGuard transport")
		}
		ctx, stop, err = operator.Open(ctx, base, session)
		if err == nil {
			defer stop()
			c, err = source.Resolve(ctx, base, dir, session, opts)
			var need installation.Need
			if errors.As(err, &need) && *planOnly {
				return printNeed(out, *machineReadable, need.Description, true)
			}
		}
		if err == nil {
			if *planOnly {
				mode = "live plan"
			} else {
				mode = "reconcile"
			}
			access, err = observe.InDirectory(c, dir)
			if err == nil {
				d, p, installed, err = observePlatform(ctx, c, source, session, access, *planOnly, step, detail)
			}
		}
	}
	if err != nil {
		fmt.Fprintln(errOut, "Reconciliation stopped,", err)
		return 1
	}
	if ctx.Err() != nil {
		p.Block("instance", "interrupted", "observation interrupted, run chomage again")
	}
	var delivered *delivery.Result
	if c.GitOps != nil && p.Converged() {
		if *fixture != "" {
			p.Block("gitops", "offline", "offline evidence cannot verify a remote delivery")
		} else {
			detail("Preparing GitOps credentials")
			operatorIdentity := session.OperatorIdentity()
			defer clear(operatorIdentity)
			writer, e := session.ClusterWriter(c)
			if e != nil {
				fmt.Fprintln(errOut, "Reconciliation stopped,", e)
				return 1
			}
			defer clear(writer)
			registryAuth, e := session.RegistryAuth(c)
			if e != nil {
				fmt.Fprintln(errOut, "Reconciliation stopped,", e)
				return 1
			}
			defer clear(registryAuth)
			authorized := func(bound intent.Config, revision string, _ []string) bool {
				return !*planOnly && revision == source.Revision() && bound.Cluster.Trust == c.Cluster.Trust && source.Verify(ctx) == nil
			}
			result, e := delivery.Reconcile(ctx, c, *path, d.State, delivery.Options{
				PlanOnly: *planOnly, Confirm: authorized, Profile: dir, Step: step, Detail: detail, Access: &access,
				ClusterWriter: writer, RegistryAuth: registryAuth, OperatorIdentity: operatorIdentity,
				Desired: &source.Desired, Revision: source.Revision(),
			})
			delivered = &result
			switch {
			case e != nil:
				p.Block("gitops", "delivery", e.Error())
			case !result.Verified:
				for _, op := range result.Proposed {
					p.Change("gitops", "delivery", op)
				}
				if result.Pending != "" {
					p.Change("gitops", "pending", result.Pending)
				}
			case c.Tunnel != nil:
				for _, name := range append([]string{c.Tunnel.Name}, slices.Sorted(maps.Keys(c.Additional))...) {
					if err := recordNetworkVerification(ctx, access, source.Desired, keys, name, *planOnly, &p); err != nil {
						p.Block(name, "verification", err.Error())
					}
				}
			}
		}
	}
	r := summarize(c, d.State, p, mode)
	r.Controllers = installed
	r.Delivery = delivered
	if err = r.print(out, *machineReadable); err != nil {
		return 1
	}
	if len(p.Blockers) > 0 {
		return 3
	}
	if len(p.Changes) > 0 {
		return 2
	}
	return 0
}

func draftPlan(keys intent.KeySet, out, errOut io.Writer, asJSON bool) int {
	if keys["git-reader"].Type != "ssh" {
		fmt.Fprintln(errOut, "The instance requires its encrypted Flux reader.")
		return 3
	}
	next := "Declare a Machine, Network, NetworkMember and controlplane ClusterMember before bootstrap"
	return printNeed(out, asJSON, next, false)
}

func printNeed(out io.Writer, asJSON bool, description string, observed bool) int {
	if asJSON {
		if json.NewEncoder(out).Encode(map[string]any{"mode": "installation plan", "converged": false, "next": description, "observed": observed}) != nil {
			return 1
		}
	} else {
		fmt.Fprintln(out, description)
		fmt.Fprintln(out, "No changes applied")
	}
	return 2
}

func offline(path string) (reconcile.State, error) {
	var s reconcile.State
	f, err := os.Open(path)
	if err != nil {
		return s, errors.New("cannot read offline observation")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > intent.MaxDocument {
		return s, errors.New("offline observation is too large or is not a regular file")
	}
	d := json.NewDecoder(io.LimitReader(f, intent.MaxDocument+1))
	d.DisallowUnknownFields()
	if d.Decode(&s) != nil || d.Decode(new(any)) != io.EOF || s.Machines == nil {
		return reconcile.State{}, errors.New("invalid observation JSON")
	}
	return s, nil
}

type summary struct {
	Mode          string              `json:"mode"`
	Nodes         []nodeSummary       `json:"nodes"`
	Kubernetes    string              `json:"kubernetes,omitempty"`
	Voters        int                 `json:"voters"`
	HealthyVoters int                 `json:"healthyVoters"`
	Flux          reconcile.Flux      `json:"flux"`
	Plan          reconcile.Plan      `json:"plan"`
	Converged     bool                `json:"converged"`
	Controllers   *controllers.Result `json:"controllers,omitempty"`
	Delivery      *delivery.Result    `json:"delivery,omitempty"`
}
type nodeSummary struct {
	Name    string              `json:"name"`
	Phase   reconcile.Phase     `json:"phase"`
	Talos   string              `json:"talos,omitempty"`
	Ready   bool                `json:"ready"`
	Healthy bool                `json:"healthy"`
	Memory  *reconcile.Capacity `json:"memory,omitempty"`
}

func validVersion(v string) string {
	if intent.Version(v) {
		return v
	}
	return ""
}
func summarize(c intent.Config, s reconcile.State, p reconcile.Plan, mode string) summary {
	r := summary{Mode: mode, Kubernetes: validVersion(s.Kubernetes), Voters: s.Voters, HealthyVoters: s.HealthyVoters, Flux: s.Flux, Plan: p, Converged: p.Converged()}
	r.Flux.Version = validVersion(r.Flux.Version)
	for _, n := range c.Names() {
		a := s.Machines[n]
		switch a.Phase {
		case reconcile.Absent, reconcile.Unreachable, reconcile.Debian, reconcile.Maintenance, reconcile.Installed, reconcile.Partial, reconcile.Repair, reconcile.Foreign, reconcile.Mismatch:
		default:
			a.Phase = "unknown"
		}
		r.Nodes = append(r.Nodes, nodeSummary{n, a.Phase, validVersion(a.Talos), a.Ready, a.Healthy, a.Memory})
	}
	return r
}
func (r summary) print(w io.Writer, asJSON bool) error {
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(r)
	}
	if r.Mode == "reconcile" && r.Converged && r.Delivery != nil && r.Delivery.Verified {
		_, err := fmt.Fprintf(w, "Ready · %d machine(s) · Kubernetes %s · Flux %s · main %.12s\n", len(r.Nodes), r.Kubernetes, r.Flux.Version, r.Delivery.Revision)
		return err
	}
	fmt.Fprintf(w, "Chomage · %s\n", r.Mode)
	for _, n := range r.Nodes {
		fmt.Fprintf(w, "%s · %s %s · ready %t · healthy %t\n", n.Name, n.Phase, n.Talos, n.Ready, n.Healthy)
		if m := n.Memory; m != nil {
			fmt.Fprintf(w, "  Memory requests %d / %d MiB allocatable\n", m.RequestedMiB, m.AllocatableMiB)
		}
	}
	fmt.Fprintf(w, "Kubernetes %s · etcd %d/%d healthy voter(s)\n", r.Kubernetes, r.HealthyVoters, r.Voters)
	if f := r.Flux; f.Observed {
		fmt.Fprintf(w, "Flux %s · source %t · kustomize %t · %d Git source(s) · %d Kustomization(s)\n", f.Version, f.SourceReady, f.KustomizeReady, f.Sources, f.Reconcilers)
	} else {
		fmt.Fprintln(w, "Flux state unknown")
	}
	if d := r.Delivery; d != nil {
		if d.Verified {
			fmt.Fprintf(w, "Git main %.12s · verified\n", d.Revision)
		}
		if d.Pending != "" {
			fmt.Fprintln(w, "PENDING ", d.Pending)
		}
	}
	for _, b := range r.Plan.Blockers {
		fmt.Fprintf(w, "BLOCKED  %s · %s\n", b.Target, b.Reason)
	}
	for _, ch := range r.Plan.Changes {
		if r.Delivery != nil && ch.Target == "gitops" && ch.Reason == r.Delivery.Pending {
			continue
		}
		if r.Mode == "reconcile" && (ch.Target == "flux" || ch.Target == "gitops") {
			continue
		}
		fmt.Fprintf(w, "DRIFT    %s · %s\n", ch.Target, ch.Reason)
	}
	if r.Converged {
		if r.Controllers != nil && len(r.Controllers.Applied) > 0 || r.Delivery != nil && len(r.Delivery.Applied) > 0 {
			_, err := fmt.Fprintln(w, "Changes applied and verified")
			return err
		}
		_, err := fmt.Fprintln(w, "All observed checks passed · no changes")
		return err
	}
	if (r.Delivery != nil || r.Controllers != nil) && r.Mode == "reconcile" {
		_, err := fmt.Fprintln(w, "Convergence unconfirmed · inspect the current state before retrying")
		return err
	}
	_, err := fmt.Fprintln(w, "No changes applied")
	return err
}
