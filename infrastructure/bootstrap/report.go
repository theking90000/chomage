package main

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/bootstrap/versions"
	"github.com/theking90000/chomage/integrations/flux/controllers"
	"github.com/theking90000/chomage/integrations/flux/delivery"
)

func (cmd command) stopped(err error) int {
	fmt.Fprintln(cmd.errOut, "Reconciliation stopped,", err)
	return 1
}

func (cmd command) printValidation(desired instance.Config, draft bool) int {
	mismatch := versions.Check(desired.Cluster)
	var deferred []string
	if cmd.schemas == "" {
		for _, k := range desired.ExternalKinds() {
			deferred = append(deferred, k.APIVersion()+" "+k.Kind)
		}
		for _, permission := range desired.Permissions {
			for _, rule := range permission.Rules {
				if group := rule.APIGroups[0]; catalog.ExternalGroup(group) {
					for _, resource := range rule.Resources {
						deferred = append(deferred, "Permission target "+resource+"."+group)
					}
				}
			}
		}
		slices.Sort(deferred)
		deferred = slices.Compact(deferred)
	}
	if cmd.json {
		result := map[string]any{"valid": true}
		if len(deferred) != 0 {
			result["deferredSchemas"] = deferred
		}
		if draft {
			result["draft"], result["ready"] = true, false
		}
		if mismatch != nil {
			result["versionMismatch"], result["ready"] = mismatch.Error(), false
		}
		if json.NewEncoder(cmd.out).Encode(result) != nil {
			return 1
		}
	} else if mismatch != nil {
		fmt.Fprintln(cmd.out, "Valid configuration ·", mismatch)
	} else {
		fmt.Fprintf(cmd.out, "Valid configuration · %d machine(s) · supported platform versions\n", len(desired.Machines))
	}
	if !cmd.json && len(deferred) != 0 {
		fmt.Fprintln(cmd.out, "Deferred schema validation for", strings.Join(deferred, ", "))
		fmt.Fprintln(cmd.out, "Use --validate --schemas <directory> to check these against local CRDs.")
	}
	if mismatch != nil {
		return 3
	}
	return 0
}

func (cmd command) report(r summary) int {
	if err := r.print(cmd.out, cmd.json); err != nil {
		return 1
	}
	if len(r.Plan.Blockers) > 0 {
		return 3
	}
	if len(r.Plan.Changes) > 0 {
		return 2
	}
	return 0
}

func draftPlan(keys coreapi.KeySet, out, errOut io.Writer, asJSON bool) int {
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
	Name     string              `json:"name"`
	Phase    reconcile.Phase     `json:"phase"`
	Talos    string              `json:"talos,omitempty"`
	Ready    *bool               `json:"ready"`
	Healthy  *bool               `json:"healthy"`
	Cordoned bool                `json:"cordoned,omitempty"`
	Memory   *reconcile.Capacity `json:"memory,omitempty"`
}

func validVersion(v string) string {
	if coreapi.Version(v) {
		return v
	}
	return ""
}

func summarize(c instance.Config, s reconcile.State, p reconcile.Plan, mode string) summary {
	r := summary{Mode: mode, Kubernetes: validVersion(s.Kubernetes), Voters: s.Voters, HealthyVoters: s.HealthyVoters, Flux: s.Flux, Plan: p, Converged: p.Converged()}
	r.Flux.Version = validVersion(r.Flux.Version)
	for _, n := range c.Names() {
		a := s.Machines[n]
		switch a.Phase {
		case reconcile.Absent, reconcile.Unreachable, reconcile.Debian, reconcile.Maintenance, reconcile.Installed, reconcile.Partial, reconcile.Repair, reconcile.Foreign, reconcile.Mismatch:
		default:
			a.Phase = "unknown"
		}
		r.Nodes = append(r.Nodes, nodeSummary{n, a.Phase, validVersion(a.Talos), a.Ready, a.Healthy, a.Cordoned, a.Memory})
	}
	return r
}

func healthValue(value *bool) string {
	if value == nil {
		return "unknown"
	}
	return strconv.FormatBool(*value)
}

func (r summary) print(w io.Writer, asJSON bool) error {
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(r)
	}
	var applications strings.Builder
	if r.Delivery != nil && r.Delivery.Applications != nil {
		a := r.Delivery.Applications
		fmt.Fprintf(&applications, "Applications · %d ready · %d progressing · %d blocked · %d failed · %d unknown\n", a.Ready, a.Progressing, a.Blocked, a.Failed, a.Unknown)
		for _, app := range a.Details {
			fmt.Fprintf(&applications, "  %s · %s · %s\n", app.Name, app.State, app.Message)
		}
	}
	if r.Delivery != nil {
		for _, binding := range r.Delivery.Credentials {
			fmt.Fprintf(&applications, "Key/%s · %s · Application/%s UID %s · %s/consumer ready %t\n", binding.Key, binding.Revision, binding.Application, binding.UID, binding.Namespace, binding.Ready)
		}
	}
	if r.Mode == "reconcile" && r.Converged && r.Delivery != nil && r.Delivery.Verified {
		_, err := fmt.Fprintf(w, "Platform ready · %d machine(s) · Kubernetes %s · Flux %s · main %.12s\n%s", len(r.Nodes), r.Kubernetes, r.Flux.Version, r.Delivery.Revision, applications.String())
		return err
	}
	fmt.Fprintf(w, "Chomage · %s\n", r.Mode)
	for _, n := range r.Nodes {
		fmt.Fprintf(w, "%s · %s %s · Kubernetes ready %s · Talos healthy %s\n", n.Name, n.Phase, n.Talos, healthValue(n.Ready), healthValue(n.Healthy))
		if m := n.Memory; m != nil {
			fmt.Fprintf(w, "  Memory requests %d / %d MiB allocatable\n", m.RequestedMiB, m.AllocatableMiB)
		}
	}
	fmt.Fprintf(w, "Kubernetes %s · etcd %d/%d healthy voter(s)\n", r.Kubernetes, r.HealthyVoters, r.Voters)
	if f := r.Flux; f.Observed {
		fmt.Fprintf(w, "Flux %s · source %t · kustomize %t · %d Git source(s) · %d Kustomization(s)", f.Version, f.SourceReady, f.KustomizeReady, f.Sources, f.Reconcilers)
		if r.Delivery != nil {
			fmt.Fprint(w, " before GitOps reconciliation")
		}
		fmt.Fprintln(w)
	} else {
		fmt.Fprintln(w, "Flux state unknown")
	}
	if d := r.Delivery; d != nil && d.Verified {
		fmt.Fprintf(w, "Git main %.12s · verified\n", d.Revision)
	}
	if d := r.Delivery; d != nil && !d.Verified && len(d.Components) != 0 {
		fmt.Fprintln(w, "Platform components · last observed")
		for _, component := range d.Components {
			fmt.Fprintln(w, " ", component)
		}
	}
	for _, b := range r.Plan.Blockers {
		label := "BLOCKED"
		if b.Code == "failed" || b.Code == "unknown" {
			label = strings.ToUpper(b.Code)
		}
		fmt.Fprintf(w, "%-8s %s · %s\n", label, b.Target, b.Reason)
	}
	for _, ch := range r.Plan.Changes {
		if ch.Code == "pending" {
			fmt.Fprintf(w, "PENDING  %s · %s\n", ch.Target, ch.Reason)
			continue
		}
		if r.Mode == "reconcile" && (ch.Target == "flux" || ch.Target == "gitops") {
			continue
		}
		fmt.Fprintf(w, "DRIFT    %s · %s\n", ch.Target, ch.Reason)
	}
	fmt.Fprint(w, applications.String())
	if r.Converged {
		if r.Controllers != nil && len(r.Controllers.Applied) > 0 || r.Delivery != nil && len(r.Delivery.Applied) > 0 {
			_, err := fmt.Fprintln(w, "Changes applied and verified")
			return err
		}
		_, err := fmt.Fprintln(w, "Platform checks passed · no changes")
		return err
	}
	if (r.Delivery != nil || r.Controllers != nil) && r.Mode == "reconcile" {
		_, err := fmt.Fprintln(w, "Convergence unconfirmed · inspect the current state before retrying")
		return err
	}
	_, err := fmt.Fprintln(w, "No changes applied")
	return err
}
