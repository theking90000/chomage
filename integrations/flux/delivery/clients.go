package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// Withdraw access before releasing an Application back to the ordinary
// controller. Activate the approved workload only after Flux has excluded it.
type clientPlan struct {
	name, pin              string
	objects                []kubernetes.Object
	remove, install, grant []action
}

func (k client) planClients(ctx context.Context, previous []string) ([]clientPlan, error) {
	names := map[string]bool{}
	for _, name := range previous {
		names[name] = true
	}
	for _, p := range k.config.Permissions {
		names[p.Application] = true
	}
	// Also find interrupted withdrawals, even after loss of the instance sync.
	spaces, err := k.list(ctx, "v1", "Namespace", "/api/v1/namespaces?labelSelector="+url.QueryEscape(flux.EditorClientLabel+"=true"))
	if err != nil {
		return nil, err
	}
	for _, ns := range spaces {
		name, ok := strings.CutPrefix(field(ns, "metadata", "name"), intent.ClientPrefix)
		if !ok || !intent.Name(name) || intent.BootstrapApplication(name) || field(ns, "metadata", "labels", flux.InstanceLabel) != k.config.Cluster.Trust.SystemUID {
			return nil, errors.New("unverified editor client namespace")
		}
		names[name] = true
	}
	var plans []clientPlan
	for _, name := range slices.Sorted(maps.Keys(names)) {
		app := k.config.Applications[name]
		var pin string
		if k.config.HasPermissions(name) {
			pin, err = k.chartPin(ctx, app)
			if err != nil {
				return nil, fmt.Errorf("resolve editor client %s, %w", name, err)
			}
		}
		auth := k.registryAuth[k.config.Registries[app.Package.Registry].Credential]
		p := clientPlan{name: name, pin: pin, objects: flux.ClientResources(k.config, name, pin, auth)}
		if err := k.inspectClient(ctx, &p); err != nil {
			return nil, fmt.Errorf("inspect editor client %s, %w", name, err)
		}
		if pin != "" || len(p.remove) > 0 {
			plans = append(plans, p)
		}
	}
	return plans, nil
}

func (k client) inspectClient(ctx context.Context, p *clientPlan) error {
	space := p.objects[0]
	ns := space.Metadata.Name
	live, err := k.get(ctx, space)
	if err != nil {
		return err
	}
	if live == nil && p.pin == "" {
		return nil
	}
	if _, err := inspect(space, live); err != nil {
		return err
	}
	observed := make([]kubernetes.Fields, len(p.objects))
	if live != nil {
		// A previously private chart may have become public.
		if p.pin != "" && k.config.Registries[k.config.Applications[p.name].Package.Registry].Credential == "" {
			secret := flux.PullSecret(ns, nil)
			secret.Metadata.Labels = map[string]string{flux.OwnerLabel: flux.Owner, flux.InstanceLabel: k.config.Cluster.Trust.SystemUID}
			old, err := k.get(ctx, secret)
			if err != nil {
				return err
			}
			if old != nil {
				if _, err := inspect(secret, old); err != nil {
					return err
				}
				k.uids[key(secret)] = field(old, "metadata", "uid")
				p.remove = append(p.remove, *conditional(secret, old))
			}
		}
		rest, err := k.readAll(ctx, p.objects[1:])
		if err != nil {
			return err
		}
		observed[0] = live
		copy(observed[1:], rest)
	}
	for i, o := range p.objects {
		k.uids[key(o)] = field(observed[i], "metadata", "uid")
	}
	if live != nil {
		if err := k.guardClient(ctx, p.objects); err != nil {
			return err
		}
		if p.pin != "" {
			for _, account := range []string{flux.ClientAccount, flux.ApplicationInstaller} {
				if k.uids["RoleBinding/"+ns+"/"+account] != "" && (k.uids["Role/"+ns+"/"+account] == "" || k.uids["ServiceAccount/"+ns+"/"+account] == "") {
					return errRole
				}
			}
		}
		if p.pin != "" && k.uids["HelmRelease/"+ns+"/"+p.name] == "" {
			if err := k.checkWorkloads(ctx, ns); err != nil {
				return err
			}
		}
	}
	return p.compare(k.config, observed)
}

func (k client) guardClient(ctx context.Context, objects []kubernetes.Object) error {
	space := objects[0].Metadata.Name
	for kind, api := range map[string]string{"Role": rbac, "RoleBinding": rbac, "Kustomization": "kustomize.toolkit.fluxcd.io/v1", "HelmRelease": "helm.toolkit.fluxcd.io/v2"} {
		approved := map[string]string{}
		for _, o := range objects {
			if uid := k.uids[key(o)]; o.Kind == kind && uid != "" {
				approved[o.Metadata.Name] = uid
			}
		}
		if err := k.checkInventory(ctx, space, api, kind, approved); err != nil {
			return fmt.Errorf("unverified %s inventory in %s, %w", kind, space, err)
		}
	}
	return nil
}

func (p *clientPlan) compare(c intent.Config, observed []kubernetes.Fields) error {
	replaceWorkload := false
	for i, o := range p.objects {
		live := observed[i]
		change, err := compareObject(c, o, live)
		if err != nil {
			return err
		}
		if p.pin == "" {
			if live != nil && o.Kind != "Namespace" {
				p.remove = append(p.remove, *conditional(o, live))
			}
			continue
		}
		if isClientGrant(o) {
			if o.Kind == "RoleBinding" && live != nil && (replaceWorkload || len(p.grant) > 0) {
				p.remove = append(p.remove, *conditional(o, live))
				change = &action{object: o, create: true}
			}
			if change != nil {
				p.grant = append(p.grant, *change)
			}
		} else if change != nil {
			p.install = append(p.install, *change)
			if o.Kind == "HelmRelease" || o.Kind == "OCIRepository" {
				replaceWorkload = true
			}
		}
	}
	// The binding is rendered last. Keep the installer until Helm has
	// finalized the release. Never delete a namespace and its unrelated data.
	slices.Reverse(p.remove)
	return nil
}

func isClientGrant(o kubernetes.Object) bool {
	return o.Metadata.Name == flux.ClientAccount && (o.Kind == "Role" || o.Kind == "RoleBinding")
}

func (k client) withdraw(ctx context.Context, a action) error {
	if err := k.checkDispatch(ctx); err != nil {
		return err
	}
	live, err := k.stable(ctx, a.object)
	if err != nil {
		return err
	}
	if live == nil || field(live, "metadata", "resourceVersion") != a.resourceVersion {
		return errConcurrent
	}
	payload, err := json.Marshal(kubernetes.Fields{"apiVersion": "v1", "kind": "DeleteOptions", "preconditions": kubernetes.Fields{"uid": a.uid, "resourceVersion": a.resourceVersion}})
	if err != nil {
		return err
	}
	path := collection(a.object) + "/" + a.object.Metadata.Name
	if err := k.checkScope(); err != nil {
		return err
	}
	reply, err := k.call(ctx, "DELETE", path, payload)
	clear(reply)
	if err != nil {
		return fmt.Errorf("unconfirmed removal of %s, %w", key(a.object), err)
	}
	for {
		data, err := k.call(ctx, "GET", path, nil)
		if apierrors.IsNotFound(err) {
			delete(k.uids, key(a.object))
			return nil
		}
		if err != nil {
			return err
		}
		var status struct {
			Metadata struct {
				UID               string
				DeletionTimestamp string
			}
		}
		err = json.Unmarshal(data, &status)
		clear(data)
		if err != nil || status.Metadata.UID != a.uid || status.Metadata.DeletionTimestamp == "" {
			return errConcurrent
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func (k client) clientReady(ctx context.Context, p clientPlan) (deliveryState, error) {
	objects := slices.DeleteFunc(slices.Clone(p.objects), func(o kubernetes.Object) bool {
		return slices.ContainsFunc(p.grant, func(a action) bool { return key(o) == key(a.object) })
	})
	live, err := k.readAll(ctx, objects)
	if err != nil {
		return deliveryState{}, err
	}
	for i, o := range objects {
		if k.uids[key(o)] != field(live[i], "metadata", "uid") {
			return deliveryState{}, errConcurrent
		}
		if change, err := compareObject(k.config, o, live[i]); err != nil || change != nil {
			return deliveryState{}, fmt.Errorf("unverified editor client %s", key(o))
		}
		if (o.Kind == "OCIRepository" || o.Kind == "HelmRelease") && !current(live[i], o.Kind, p.pin) {
			return fluxWait(live[i], key(o)), nil
		}
	}
	return deliveryState{}, k.guardClient(ctx, p.objects)
}

// Wait for Flux to prune the ordinary Application and Kubernetes to
// garbage collect its release before deploying under a trusted identity.
func (k client) activateClient(ctx context.Context, p clientPlan, planOnly bool, step func(string), out *Result) error {
	ns := k.config.GitOps.WorkloadNamespace
	for _, o := range []kubernetes.Object{
		kubernetes.Resource(intent.LocalAPIVersion, "Application", ns, p.name, nil),
		kubernetes.Resource("helm.toolkit.fluxcd.io/v2", "HelmRelease", ns, p.name, nil),
	} {
		live, err := k.get(ctx, o)
		if err != nil {
			return err
		}
		if live != nil {
			out.Pending = "waiting for removal of " + key(o) + " before granting editor access"
			return nil
		}
	}
	apply := func(changes []action) error {
		if len(changes) == 0 {
			return nil
		}
		if planOnly {
			return errConcurrent
		}
		if err := k.checkSource(ctx); err != nil {
			return err
		}
		if err := k.checkDispatch(ctx); err != nil {
			return err
		}
		for _, a := range changes {
			if err := k.applyOnce(ctx, a); err != nil {
				return err
			}
			out.Applied = append(out.Applied, "verified "+a.description())
		}
		return nil
	}
	if err := apply(p.install); err != nil {
		return err
	}
	last := ""
	for {
		state, err := k.clientReady(ctx, p)
		if err != nil {
			return err
		}
		if state.message == "" {
			if len(p.grant) == 0 {
				return nil
			}
			if err := apply(p.grant); err != nil {
				return err
			}
			p.grant = nil
			continue
		}
		if planOnly || state.stop != "" {
			out.Pending, err = state.progress()
			return err
		}
		if last != state.message {
			step(state.message)
			last = state.message
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}
