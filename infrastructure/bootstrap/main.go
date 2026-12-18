// Command bootstrap validates an instance before discovery and reconciliation.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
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
	if len(args) > 0 && (args[0] == "init" || args[0] == "create" || args[0] == "recovery") {
		var err error
		switch args[0] {
		case "init":
			err = initialize(ctx, args[1:], out, errOut)
		case "create":
			err = installation.Create(ctx, args[1:], out)
		case "recovery":
			err = recoverProfile(ctx, args[1:], out)
		}
		if err != nil {
			fmt.Fprintln(errOut, "Stopped,", err)
			return 1
		}
		return 0
	}
	fs := flag.NewFlagSet("bootstrap", flag.ContinueOnError)
	fs.SetOutput(errOut)
	fs.Usage = func() {
		fmt.Fprintln(errOut, "Usage\n  bootstrap init [directory] [options]\n  bootstrap create [machine|tunnel]\n  bootstrap [options]\n  bootstrap kubectl <args...>\n  bootstrap talosctl <args...>\n  bootstrap recovery <seal|check|restore|password|reissue>\n\nRun from an instance checkout. Use init --help, create --help or recovery --help for details.")
		fs.PrintDefaults()
	}
	path := fs.String("config", ".", "instance directory or individual YAML stream for offline use")
	fixture := fs.String("offline", "", "synthetic JSON observation, no network or writes")
	validate := fs.Bool("validate", false, "validate without credentials or network access")
	planOnly := fs.Bool("plan", false, "observe and plan without publishing or applying changes")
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
	files, err := intent.ReadFiles(*path)
	var c intent.Config
	if err == nil {
		if *fixture != "" {
			c, err = files.Compile()
		} else {
			c, err = files.Draft()
		}
	}
	if err == nil {
		err = flux.CheckRepositoryClient(c)
	}
	if err != nil {
		fmt.Fprintln(errOut, "Configuration rejected,", err)
		return 1
	}
	draft := c.NeedsInstallation()
	if *validate {
		switch {
		case draft && *machineReadable:
			fmt.Fprintln(out, `{"valid":true,"draft":true,"ready":false}`)
		case draft && c.Cluster.Trust.SystemUID != "":
			fmt.Fprintf(out, "Valid draft · %d machine(s) · worker enrollment pending\n", len(c.Machines))
		case draft:
			fmt.Fprintf(out, "Valid draft · %d machine(s) · platform binding pending\n", len(c.Machines))
		case *machineReadable:
			fmt.Fprintln(out, `{"valid":true}`)
		default:
			fmt.Fprintf(out, "Valid configuration · %d machine(s)\n", len(c.Machines))
		}
		return 0
	}
	if *fixture == "" {
		info, e := os.Stat(*path)
		if e != nil || !info.IsDir() {
			fmt.Fprintln(errOut, "Use the complete instance directory for live access, with its Key resources or explicit TALOSCONFIG and KUBECONFIG.")
			return 1
		}
	}
	if draft && *planOnly {
		return draftPlan(files, c, out, errOut, *machineReadable)
	}
	timeout := 15 * time.Minute
	if draft {
		timeout = time.Hour
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var d observe.Discovery
	var p reconcile.Plan
	var installed *controllers.Result
	var dir string
	var session *profile.Session
	mode := "read only"
	if *fixture != "" {
		mode = "offline simulation"
		d.State, err = offline(*fixture)
		p = compare(c, d)
	} else {
		var ring intent.KeySet
		ring, err = files.Keys()
		if err == nil && ring == nil && (draft || c.GitOps != nil) {
			err = errors.New("expected the instance Key resources, check the complete checkout or initialize a protected instance")
		}
		if err == nil && ring != nil {
			if draft {
				session, err = profile.OpenInstallation(ctx, *path, c, renewalApproval(c, *planOnly))
			} else {
				session, err = profile.OpenRuntime(ctx, *path, c, renewalApproval(c, *planOnly))
			}
			if err == nil {
				defer session.Close()
				if draft {
					c, err = installation.Run(ctx, *path, c, session)
					if err != nil {
						fmt.Fprintln(errOut, "Installation stopped,", err)
						return 3
					}
				}
				dir, err = session.Runtime()
				if err == nil {
					var stop func()
					ctx, stop, err = operator.Open(ctx, c, session)
					if err == nil {
						defer stop()
					}
				}
			}
		}
		if err == nil {
			if *planOnly {
				mode = "live plan"
			} else if c.GitOps != nil {
				mode = "reconcile"
			}
			d, p, installed, err = observePlatform(ctx, c, *path, dir, *planOnly)
		}
	}
	if err != nil {
		fmt.Fprintln(errOut, "Reconciliation stopped,", err)
		return 1
	}
	if ctx.Err() != nil {
		p.Block("instance", "interrupted", "observation interrupted, run bootstrap again")
	}
	var delivered *delivery.Result
	if c.GitOps != nil && p.Converged() {
		if *fixture != "" {
			p.Block("gitops", "offline", "offline evidence cannot verify a remote delivery")
		} else {
			writer, e := session.RepositoryWriter(c)
			if e != nil {
				fmt.Fprintln(errOut, "Reconciliation stopped,", e)
				return 1
			}
			defer clear(writer)
			result, e := delivery.Reconcile(ctx, c, *path, d.State, delivery.Options{PlanOnly: *planOnly, Confirm: confirmDelivery, Profile: dir, RepositoryWriter: writer})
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

func draftPlan(files intent.Files, c intent.Config, out, errOut io.Writer, asJSON bool) int {
	next, err := installation.Next(c)
	k, e := files.Keys()
	if err == nil && (e != nil || k == nil || k["publisher"].PublicKey == "" || k["flux"].PublicKey == "") {
		err = errors.New("installation requires encrypted publisher and Flux keys")
	}
	if err != nil {
		fmt.Fprintln(errOut, "Installation blocked,", err)
		return 3
	}
	stage := c.Cluster.Trust.Pending
	if stage == "" {
		stage = "unbound"
		if c.Cluster.Trust.SystemUID != "" {
			stage = "worker-declared"
		}
	}
	if asJSON {
		if json.NewEncoder(out).Encode(map[string]any{"mode": "installation plan", "converged": false, "checkpoint": stage, "next": next, "observed": false}) != nil {
			return 1
		}
	} else {
		fmt.Fprintf(out, "Installation plan · %s · offline\n%s\n", stage, next)
		if message := installation.TunnelPlan(c); message != "" {
			fmt.Fprintln(out, message)
		}
		fmt.Fprintln(out, "No machine contacted or changed. Run bootstrap to verify live state and review each operation.")
	}
	return 2
}

// A plan may read existing credentials but never mints a new certificate.
// Renewal is independent of every Git or platform write approval.
func renewalApproval(c intent.Config, planOnly bool) func(profile.Reissued) bool {
	if planOnly {
		return nil
	}
	return func(r profile.Reissued) bool {
		tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
		if err != nil {
			return false
		}
		defer tty.Close()
		return askRenewal(tty, tty, c, r)
	}
}

func askRenewal(in io.Reader, out io.Writer, c intent.Config, r profile.Reissued) bool {
	var clients []string
	if r.Talos {
		clients = append(clients, "Talos")
	}
	if r.Kubernetes {
		clients = append(clients, "Kubernetes")
	}
	if len(clients) == 0 || c.ValidateCredentials() != nil || r.Expires.IsZero() {
		return false
	}
	trust := c.Cluster.Trust
	identity := trust.SystemUID
	retention := "The Key resources stay unchanged."
	if c.NeedsInstallation() {
		if identity == "" {
			identity = "initial binding pending"
		}
		identity += fmt.Sprintf("\nInstalling %s · Talos CA %s · Kubernetes CA %s", c.InstallTarget(), trust.TalosCA, trust.KubernetesCA)
		retention = "Use these credentials now and include them in the encrypted Key resources at the next separately approved installation checkpoint."
	}
	_, err := fmt.Fprintf(out, "Review cluster %s · %s\nExpired administrative clients · %s\nUse the pinned signers to issue temporary credentials with the original roles.\nMaximum lifetime 24 hours · first client expiration %s\n%s This grants no permission to change Git or the platform.\nType renew %s to proceed, or press Enter to cancel. ",
		c.Cluster.Name, identity, strings.Join(clients, ", "), r.Expires.UTC().Format(time.RFC3339), retention, c.Cluster.Name)
	if err != nil {
		return false
	}
	answer, err := bufio.NewReader(io.LimitReader(in, 128)).ReadString('\n')
	return err == nil && strings.TrimSpace(answer) == "renew "+c.Cluster.Name
}

func confirmDelivery(c intent.Config, revision string, changes []string) bool {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer tty.Close()
	g := c.GitOps
	fmt.Fprintf(tty, "Review cluster %s · %s\nGit %s · main %s\nNamespaces %s and %s\n", c.Cluster.Name, c.Cluster.Trust.SystemUID, g.Repository, revision, g.SyncNamespace, g.WorkloadNamespace)
	if c.Charts != "" {
		fmt.Fprintln(tty, "Chart repository", c.Charts)
	}
	for _, change := range changes {
		fmt.Fprintln(tty, "  ", change)
	}
	fmt.Fprintf(tty, "The full committed revision will be used. Type %s to authorize this run only, or press Enter to cancel. ", c.Cluster.Name)
	answer, err := bufio.NewReader(tty).ReadString('\n')
	return err == nil && strings.TrimSpace(answer) == c.Cluster.Name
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
	if installed := r.Controllers; installed != nil {
		for _, op := range installed.Applied {
			fmt.Fprintln(w, "DONE    ", op)
		}
	}
	if d := r.Delivery; d != nil {
		for _, op := range d.Applied {
			fmt.Fprintln(w, "DONE    ", op)
		}
		if d.Verified {
			fmt.Fprintln(w, "Flux applied the verified Git revision", d.Revision)
		}
		if d.Pending != "" {
			fmt.Fprintln(w, "PENDING ", d.Pending)
		}
	}
	for _, b := range r.Plan.Blockers {
		fmt.Fprintf(w, "BLOCKED  %s · %s\n", b.Target, b.Reason)
	}
	for _, ch := range r.Plan.Changes {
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
