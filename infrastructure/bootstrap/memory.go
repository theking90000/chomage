package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	machine "github.com/siderolabs/talos/pkg/machinery/api/machine"
	talos "github.com/siderolabs/talos/pkg/machinery/client"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/internal/clients"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

func needsControlPlaneRequests(d observe.Discovery) bool {
	m := d.ControlPlaneMemory
	return m["kube-apiserver"] == "512Mi" || m["kube-controller-manager"] == "256Mi" || m["kube-scheduler"] == "64Mi"
}

// Fresh installs already have these requests. Only read an existing node's
// private machine configuration when the static pods still use Talos defaults.
func updateControlPlane(ctx context.Context, c intent.Config, a observe.Access) error {
	return editMachine(ctx, c, a, c.ControlPlanes()[0], func(raw []byte) ([]byte, error) {
		return talosconfig.WithControlPlaneRequests(raw, c.Machines[c.ControlPlanes()[0]].Hostname)
	})
}

func editMachine(ctx context.Context, c intent.Config, a observe.Access, node string, edit func([]byte) ([]byte, error)) error {
	endpoint := c.ClientAddress(node)
	raw, name, err := a.TalosClient()
	defer clear(raw)
	if err != nil || name != c.Cluster.Name {
		return observe.ErrProfile
	}
	api, err := clients.NewTalos(ctx, raw, name, c.ClientAddress(c.ControlPlanes()[0]))
	if err != nil {
		return err
	}
	defer api.Close()
	const kind = "MachineConfigs.config.talos.dev"
	read := func() ([]byte, error) {
		b, err := api.Resources(ctx, endpoint, "config", kind)
		defer clear(b)
		if err != nil {
			return nil, err
		}
		configs, ok := clients.Resources[string](b, endpoint, "config", kind)
		active := configs["v1alpha1"]
		if !ok || active == "" || !(len(configs) == 1 || len(configs) == 2 && configs["persistent"] == active) {
			return nil, errors.New("ambiguous active or staged Talos configuration")
		}
		return []byte(active), nil
	}
	current, err := read()
	defer clear(current)
	if err != nil {
		return err
	}
	payload, err := edit(current)
	defer clear(payload)
	if err != nil || payload == nil {
		return err
	}
	before, err := talosconfig.ConfigDigest(current)
	if err != nil {
		return err
	}
	after, err := talosconfig.ConfigDigest(payload)
	if err != nil || before == after {
		return err
	}
	for _, preview := range []bool{true, false} {
		if !preview {
			live, err := read()
			defer clear(live)
			sum, e := talosconfig.ConfigDigest(live)
			if err != nil || e != nil || sum != before {
				return errors.New("Talos configuration changed during preview")
			}
		}
		req := &machine.ApplyConfigurationRequest{Mode: machine.ApplyConfigurationRequest_NO_REBOOT, DryRun: preview, Data: payload}
		resp, err := api.ApplyConfiguration(talos.WithNode(ctx, endpoint), req)
		if err != nil || len(resp.GetMessages()) != 1 || !clients.ValidNode(resp.Messages[0].GetMetadata(), endpoint) ||
			resp.Messages[0].GetMode() != req.Mode || len(resp.Messages[0].GetWarnings()) != 0 {
			return fmt.Errorf("Talos no-reboot request unconfirmed (dry run %t), recheck before retrying", preview)
		}
	}
	// Peer status cannot confirm a firewall-only edit. Read back the
	// active configuration after Talos accepted the no-reboot request.
	live, err := read()
	defer clear(live)
	sum, e := talosconfig.ConfigDigest(live)
	if err != nil || e != nil || sum != after {
		return errors.New("Talos configuration update unconfirmed on " + node + ", rerun chomage to inspect the active configuration")
	}
	return nil
}

// Talos 1.14 exposes only image and enabled for CoreDNS. Guard the stock
// Deployment by its manager and version before replacing one request.
const dnsPath = "/apis/apps/v1/namespaces/kube-system/deployments/coredns"

func dnsPatch(ctx context.Context, a observe.Access) ([]byte, error) {
	b, err := a.Kubernetes(ctx, "GET", dnsPath, nil, 1<<20)
	if err != nil {
		return nil, err
	}
	var d struct {
		Metadata metav1.ObjectMeta
		Spec     struct {
			Template struct {
				Spec struct {
					ServiceAccountName string
					Containers         []struct {
						Name      string
						Resources struct{ Requests map[string]string }
					}
				}
			}
		}
	}
	if json.Unmarshal(b, &d) != nil || d.Metadata.Name != "coredns" || d.Metadata.Namespace != "kube-system" ||
		d.Metadata.DeletionTimestamp != nil || d.Metadata.ResourceVersion == "" || !intent.UUID(string(d.Metadata.UID)) {
		return nil, errors.New("cannot verify CoreDNS deployment")
	}
	spec := d.Spec.Template.Spec
	if len(spec.Containers) != 1 || spec.ServiceAccountName != "coredns" || spec.Containers[0].Name != "coredns" ||
		spec.Containers[0].Resources.Requests["memory"] != "70Mi" || d.Metadata.Labels["k8s-app"] != "kube-dns" ||
		!slices.ContainsFunc(d.Metadata.ManagedFields, func(f metav1.ManagedFieldsEntry) bool { return f.Manager == "talos" }) {
		return nil, nil
	}
	const path = "/spec/template/spec/containers/0/resources/requests/memory"
	return json.Marshal([]map[string]string{
		{"op": "test", "path": "/metadata/uid", "value": string(d.Metadata.UID)},
		{"op": "test", "path": "/metadata/resourceVersion", "value": d.Metadata.ResourceVersion},
		{"op": "test", "path": path, "value": "70Mi"},
		{"op": "replace", "path": path, "value": "32Mi"},
	})
}

func waitForControlPlane(ctx context.Context, c intent.Config, a observe.Access) (observe.Discovery, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return observe.Discovery{}, errors.New("control plane rollout unconfirmed, rerun chomage")
		case <-time.After(4 * time.Second):
		}
		d, err := a.Live(ctx, c)
		m := d.ControlPlaneMemory
		if err == nil && controllerCandidate(c, d, compare(c, d)) && m["kube-apiserver"] == "384Mi" && m["kube-controller-manager"] == "128Mi" && m["kube-scheduler"] == "48Mi" {
			return d, nil
		}
	}
}
