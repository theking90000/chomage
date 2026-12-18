package delivery

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/theking90000/chomage/applications"
	"github.com/theking90000/chomage/applications/flux"
	"github.com/theking90000/chomage/applications/http"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

type Result struct {
	Revision string   `json:"revision,omitempty"`
	Proposed []string `json:"proposed,omitempty"`
	Applied  []string `json:"applied,omitempty"`
	Pending  string   `json:"pending,omitempty"`
	Verified bool     `json:"verified"`
}

func checkCapacity(c intent.Config, state reconcile.State) error {
	needed := map[string]int64{}
	for _, s := range c.Services {
		needed[s.Machine] += httpapp.MemoryMiB
	}
	for n, request := range needed {
		capacity := state.Machines[n].Memory
		if capacity == nil || capacity.RequestedMiB < 0 || capacity.AllocatableMiB <= 0 {
			return errors.New("verified memory accounting required")
		}
		// Allow for another full rollout and leave 24 MiB for system changes.
		if capacity.AllocatableMiB-capacity.RequestedMiB < request+24 {
			return fmt.Errorf("insufficient scheduling headroom on %s", n)
		}
	}
	return nil
}

// Run only accepts freshly obtained evidence from the live CLI path. The
// application controller has exclusive ownership of generated resources.
func Run(ctx context.Context, c intent.Config, path string, state reconcile.State, planOnly bool) (Result, error) {
	var out Result
	if c.GitOps == nil || !reconcile.Compare(c, state).Converged() {
		return out, errors.New("healthy verified platform required")
	}
	a, err := acquire(c)
	if err != nil {
		return out, err
	}
	defer a.close()
	access, err := observe.Credentials(c)
	if err != nil {
		return out, err
	}
	k := client{access: access, config: c, approval: a}
	repo, err := openRepository(ctx, path, c)
	if err != nil {
		return out, err
	}
	repo.readURL = c.GitOps.Repository
	repo.profile = a.configDir
	p, err := repo.plan(ctx, c)
	if err != nil {
		return out, err
	}
	if err = k.checkUID(ctx); err != nil {
		return out, err
	}
	objects := flux.BindingResources(c, a.identity, a.knownHosts)
	changes, err := k.inspectAll(ctx, objects)
	if err != nil {
		return out, err
	}
	if p.changed || len(changes) > 0 {
		if err = checkCapacity(c, state); err != nil {
			return out, err
		}
	}
	if p.changed {
		out.Proposed = append(out.Proposed, "publish generated application tree")
	}
	for _, ch := range changes {
		op := "repair"
		if ch.create {
			op = "create"
		}
		out.Proposed = append(out.Proposed, op+" "+ch.object.Kind+" "+ch.object.Metadata.Name)
	}
	if len(out.Proposed) > 0 && planOnly {
		return out, nil
	}
	if len(out.Proposed) > 0 {
		if err = a.valid(c); err != nil {
			return out, err
		}
	}
	if err = repo.clean(ctx, c); err != nil {
		return out, err
	}
	head := p.previous
	if p.changed {
		if err = k.checkUID(ctx); err != nil {
			return out, err
		}
		head, err = repo.publish(ctx, p)
		if err != nil {
			return out, err
		}
		out.Applied = append(out.Applied, "published generated application tree")
	}
	out.Revision = head
	for _, ch := range changes {
		if err = repo.clean(ctx, c); err != nil {
			return out, err
		}
		if err = k.apply(ctx, ch); err != nil {
			return out, err
		}
		out.Applied = append(out.Applied, "verified "+ch.object.Kind+" "+ch.object.Metadata.Name)
	}
	if remote, e := repo.head(ctx); e != nil || remote != head {
		return out, errors.New("generated revision changed before verification")
	}
	// Do not annotate Flux objects to trigger reconciliation. Verify the commit
	// observed by the controllers and then exercise the application's HTTP path.
	for {
		out.Pending, err = k.postconditions(ctx, head)
		if err != nil {
			return out, err
		}
		if out.Pending == "" {
			if err = repo.clean(ctx, c); err != nil {
				return out, err
			}
			out.Verified = true
			return out, nil
		}
		if planOnly {
			return out, nil
		}
		select {
		case <-ctx.Done():
			return out, errors.New("convergence interrupted, rerun bootstrap")
		case <-time.After(5 * time.Second):
		}
	}
}

func current(live map[string]any, kind, revision string) bool {
	status := child(live, "status")
	generation, _ := child(live, "metadata")["generation"].(float64)
	if generation < 1 || status["observedGeneration"] != generation {
		return false
	}
	conditions, _ := status["conditions"].([]any)
	ready := false
	for _, item := range conditions {
		condition, _ := item.(map[string]any)
		if condition["type"] == "Ready" && condition["status"] == "True" && condition["observedGeneration"] == generation {
			ready = true
		}
	}
	if !ready {
		return false
	}
	if kind == "GitRepository" {
		return field(status, "artifact", "revision") == revision
	}
	return field(status, "lastAppliedRevision") == revision
}
func (k client) postconditions(ctx context.Context, oid string) (string, error) {
	g := k.config.GitOps
	revision := g.Branch + "@sha1:" + oid
	if len(oid) == 64 {
		revision = g.Branch + "@sha256:" + oid
	}
	for _, binding := range []struct{ api, kind string }{{"source.toolkit.fluxcd.io/v1", "GitRepository"}, {"kustomize.toolkit.fluxcd.io/v1", "Kustomization"}} {
		o := kubernetes.Resource(binding.api, binding.kind, g.SyncNamespace, flux.Binding, nil)
		live, err := k.get(ctx, o)
		if err != nil {
			return "", err
		}
		if !current(live, o.Kind, revision) {
			return "waiting for " + o.Kind + " at the published revision", nil
		}
	}
	inv, err := k.get(ctx, kubernetes.Resource("v1", "ConfigMap", g.WorkloadNamespace, applications.Inventory, nil))
	if err != nil {
		return "", err
	}
	if inv == nil || field(inv, "data", "services") != strings.Join(k.config.ServiceNames(), ",") {
		return "waiting for the generated inventory", nil
	}
	for _, name := range k.config.ServiceNames() {
		svc := k.config.Services[name]
		d, err := k.get(ctx, kubernetes.Resource("apps/v1", "Deployment", g.WorkloadNamespace, name, nil))
		if err != nil {
			return "", err
		}
		st := child(d, "status")
		if d == nil || st["observedGeneration"] != child(d, "metadata")["generation"] || st["availableReplicas"] != float64(1) || st["updatedReplicas"] != float64(1) || st["readyReplicas"] != float64(1) {
			return "waiting for deployment " + name, nil
		}
		path := "/api/v1/namespaces/" + g.WorkloadNamespace + "/services/http:" + name + ":http/proxy/"
		body, err := k.kubectl(ctx, nil, "get", "--raw", path)
		if err != nil || string(body) != httpapp.Body(svc) {
			return "waiting for the expected HTTP response from " + name, nil
		}
	}
	for _, name := range k.config.RetireServices {
		for _, o := range []kubernetes.Object{kubernetes.Resource("v1", "ConfigMap", g.WorkloadNamespace, name, nil), kubernetes.Resource("v1", "Service", g.WorkloadNamespace, name, nil), kubernetes.Resource("apps/v1", "Deployment", g.WorkloadNamespace, name, nil)} {
			live, err := k.get(ctx, o)
			if err != nil {
				return "", err
			}
			if live != nil {
				return "waiting for controlled retirement of " + name, nil
			}
		}
	}
	return "", nil
}
