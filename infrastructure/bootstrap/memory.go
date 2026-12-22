package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/internal/clients"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/infrastructure/machines/peering"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const controlChange = "Set Talos memory requests to 384Mi for API server, 128Mi for controller manager and 48Mi for scheduler"

func memoryTargets(c instance.Config, d observe.Discovery) []string {
	var targets []string
	for _, name := range c.ControlPlanes() {
		if needsControlPlaneRequests(d.ControlPlaneMemory[name]) {
			targets = append(targets, name)
		}
	}
	return targets
}

func planMemory(p *reconcile.Plan, targets []string, dns dnsState) {
	for _, name := range targets {
		p.Change(name, "memory", controlChange)
	}
	if dns.failed && dns.memory == "32Mi" {
		p.Block("coredns", "rollout", errDNSRollout.Error())
	} else if action := dns.action(); action != "" {
		p.Change("coredns", "memory", action)
	}
}

func (live liveSession) applyMemory(ctx context.Context, c instance.Config, access observe.Access, d observe.Discovery, targets []string, dns dnsState, step func(string)) (observe.Discovery, error) {
	var err error
	for _, name := range targets {
		// Each successful rollout refreshes observations for every member.
		if !needsControlPlaneRequests(d.ControlPlaneMemory[name]) {
			continue
		}
		step(name + " · " + controlChange)
		if err := peering.ControlPlaneRequests(ctx, c, access, name, live.source.Verify); err != nil {
			return d, err
		}
		step("Waiting for the control plane to recover on " + name)
		d, err = waitForControlPlane(ctx, c, access, name)
		if err != nil {
			return d, err
		}
	}
	if len(targets) > 0 {
		for _, name := range c.ControlPlanes() {
			m := d.ControlPlaneMemory[name]
			if needsControlPlaneRequests(m) || slices.Contains(targets, name) && !controlPlaneRequestsReady(m) {
				return d, errors.New("verify control plane memory requests on " + name + " before continuing")
			}
		}
		dns, err = readDNS(ctx, access.Kubernetes)
		if err != nil {
			return d, err
		}
	}
	if action := dns.action(); action != "" {
		step(action)
		if err := dns.reconcile(ctx, access.Kubernetes, live.source.Verify); err != nil {
			return d, err
		}
		// Flux capacity checks need observations of the new replicas.
		return access.Live(ctx, c)
	}
	return d, nil
}

func needsControlPlaneRequests(m map[string]string) bool {
	return m["kube-apiserver"] == "512Mi" || m["kube-controller-manager"] == "256Mi" || m["kube-scheduler"] == "64Mi"
}

// Talos 1.14 exposes only image and enabled for CoreDNS. Guard the stock
// Deployment by its manager and version before replacing one request.
const dnsPath = "/apis/apps/v1/namespaces/kube-system/deployments/coredns"

var errDNSRollout = errors.New("CoreDNS rollout exceeded its progress deadline, inspect kube-system pods")

type dnsRequest func(context.Context, string, string, []byte, int64) ([]byte, error)

type dnsState struct {
	uid, version, memory string
	generation           int64
	ready, failed        bool
}

func readDNS(ctx context.Context, request dnsRequest) (dnsState, error) {
	b, err := request(ctx, "GET", dnsPath, nil, 1<<20)
	if err != nil {
		return dnsState{}, err
	}
	var d appsv1.Deployment
	if !clients.UniqueStream(b) || json.Unmarshal(b, &d) != nil || d.APIVersion != "apps/v1" || d.Kind != "Deployment" ||
		d.Name != "coredns" || d.Namespace != "kube-system" || d.DeletionTimestamp != nil ||
		d.ResourceVersion == "" || d.Generation < 1 || !coreapi.UUID(string(d.UID)) {
		return dnsState{}, errors.New("cannot verify CoreDNS deployment")
	}
	spec := d.Spec.Template.Spec
	if len(spec.Containers) != 1 || spec.ServiceAccountName != "coredns" || spec.Containers[0].Name != "coredns" ||
		d.Labels["k8s-app"] != "kube-dns" ||
		!slices.ContainsFunc(d.ManagedFields, func(f metav1.ManagedFieldsEntry) bool { return f.Manager == "talos" }) {
		return dnsState{}, nil
	}
	state := dnsState{uid: string(d.UID), version: d.ResourceVersion, generation: d.Generation, memory: spec.Containers[0].Resources.Requests.Memory().String()}
	if state.memory == "32Mi" || state.memory == "70Mi" {
		s := d.Status
		if d.Spec.Replicas == nil || *d.Spec.Replicas < 1 || s.ObservedGeneration > state.generation {
			return dnsState{}, errors.New("cannot verify CoreDNS replicas or generation")
		}
		state.ready, state.failed = kubernetes.DeploymentRollout(&d)
	}
	return state, nil
}

func (d dnsState) action() string {
	if d.memory == "70Mi" {
		return "Set CoreDNS memory request to 32Mi per replica"
	}
	if d.memory == "32Mi" && !d.ready {
		return "Verify CoreDNS rollout at 32Mi per replica"
	}
	return ""
}

// A timed-out PATCH may already have advanced the Deployment. Only a
// separate GET can prove the target generation and completed rollout.
func (d dnsState) reconcile(ctx context.Context, request dnsRequest, verify func(context.Context) error) error {
	if d.action() == "" {
		return nil
	}
	if d.failed && d.memory == "32Mi" {
		return errDNSRollout
	}
	var writeErr error
	if d.memory == "70Mi" {
		const path = "/spec/template/spec/containers/0/resources/requests/memory"
		patch, err := json.Marshal([]map[string]string{
			{"op": "test", "path": "/metadata/uid", "value": d.uid},
			{"op": "test", "path": "/metadata/resourceVersion", "value": d.version},
			{"op": "test", "path": path, "value": "70Mi"},
			{"op": "replace", "path": path, "value": "32Mi"},
		})
		if err != nil {
			return err
		}
		if err = verify(ctx); err != nil {
			return err
		}
		_, writeErr = request(ctx, "PATCH", dnsPath+"?fieldManager=chomage-bootstrap", patch, 1<<20)
		d.generation++
	}
	wait, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	for {
		live, err := readDNS(wait, request)
		if err != nil || live.uid != d.uid || live.generation != d.generation || live.memory != "32Mi" {
			return errors.Join(errors.New("CoreDNS update unconfirmed, check the Deployment identity, generation and request before retrying"), writeErr, err)
		}
		if live.failed {
			return errDNSRollout
		}
		if live.ready {
			return nil
		}
		select {
		case <-wait.Done():
			return errors.New("CoreDNS rollout unconfirmed, inspect kube-system pods and rerun chomage")
		case <-time.After(3 * time.Second):
		}
	}
}

func controlPlaneRequestsReady(m map[string]string) bool {
	return m["kube-apiserver"] == "384Mi" && m["kube-controller-manager"] == "128Mi" && m["kube-scheduler"] == "48Mi"
}

func waitForControlPlane(ctx context.Context, c instance.Config, a observe.Access, name string) (observe.Discovery, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return observe.Discovery{}, errors.New("control plane rollout unconfirmed on " + name + ", rerun chomage")
		case <-time.After(4 * time.Second):
		}
		d, err := a.Live(ctx, c)
		if err == nil && controllerCandidate(c, d, compare(c, d)) && controlPlaneRequestsReady(d.ControlPlaneMemory[name]) {
			return d, nil
		}
	}
}
