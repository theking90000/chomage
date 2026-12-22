package controllers

import (
	"context"
	"encoding/json"
	"maps"
	"reflect"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
)

type position struct {
	done                int
	pending             string
	uids, versions, git map[string]string
}

func (e enrollment) confirm(ctx context.Context, k cluster, c instance.Config, s position) (map[string]object, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	live, err := inventory(ctx, k, c.Cluster.Trust.SystemUID)
	if err != nil {
		return nil, "", err
	}
	current, err := e.check(ctx, k, c, live)
	if err != nil {
		return nil, "", err
	}
	if current.done != s.done || !maps.Equal(current.uids, s.uids) || !maps.Equal(current.versions, s.versions) ||
		s.uids[helmDeployment] == "" && !maps.Equal(current.git, s.git) {
		return nil, "", errChanged
	}
	return live, current.pending, nil
}

func (e enrollment) check(ctx context.Context, k cluster, c instance.Config, live map[string]object) (position, error) {
	s := position{uids: map[string]string{}, versions: map[string]string{}, git: map[string]string{}}
	expected := maps.Clone(e.base)
	for _, step := range e.steps {
		key := id(step)
		if child(live[key], "metadata", "annotations")[exportAnnotation] != child(step, "metadata", "annotations")[exportAnnotation] {
			break
		}
		expected[key] = step
		s.done++
	}
	if len(expected) != len(live) {
		return s, errForeign
	}
	nsUID := field(child(live["Namespace/"+namespace], "metadata"), "uid")
	for key, doc := range expected {
		o := live[key]
		if !owns(o) || !equivalent(bind(doc, nsUID), o, field(doc, "kind")) {
			return s, errForeign
		}
		s.uids[key] = field(child(o, "metadata"), "uid")
		if key == helmCRB || key == adminCRB {
			if !ownsGrant(o) {
				return s, errForeign
			}
			s.versions[key] = field(child(o, "metadata"), "resourceVersion")
		}
		complete, err := ready(o)
		if err != nil {
			return s, err
		}
		if !complete {
			if key != helmDeployment && !(key == helmCRD && s.done == 1) && !imageCRD(doc) {
				return s, errPlatform
			}
			s.pending = "waiting for " + key
		}
	}
	state, err := k.state(ctx)
	if err != nil {
		return s, err
	}
	if err := checkPlatform(c, state, e.steps[s.done:]); err != nil {
		return s, err
	}
	f := state.Flux
	if !f.Observed || f.Version != Version || !f.SourceReady || !f.KustomizeReady {
		return s, errPlatform
	}
	if expected[helmDeployment] != nil {
		if !f.HelmReady {
			s.pending = "waiting for " + helmDeployment
		}
		return s, nil
	}
	if f.HelmReady {
		return s, errChanged
	}
	// The existing Git pair can stay active. No other reconciliations,
	// especially a waiting HelmRelease, may inherit newly installed powers.
	for key, doc := range expected {
		if doc["kind"] != "CustomResourceDefinition" || !established(live[key]) {
			continue
		}
		items, err := resourcesFor(ctx, k, doc)
		if err != nil {
			return s, err
		}
		if len(items) == 0 {
			continue
		}
		kind := field(child(doc, "spec", "names"), "kind")
		if len(items) != 1 || !matchesBinding(e.git[kind], items[0]) {
			return s, errForeign
		}
		s.git[kind] = field(child(items[0], "metadata"), "uid")
	}
	if f.Sources != f.Reconcilers || f.Sources+f.Reconcilers != len(s.git) {
		return s, errForeign
	}
	return s, checkPods(ctx, k, live)
}

// Generate the two non-secret bindings using the actual product translation.
// No credentials are loaded and no Secret is read or serialized.
func expectedGit(c instance.Config) (map[string]object, error) {
	all, err := expectedBindings(c)
	if err != nil || c.GitOps == nil {
		return nil, errExport
	}
	pair := map[string]object{}
	for _, kind := range []string{"GitRepository", "Kustomization"} {
		doc := all[kind+"/"+coreapi.DefaultSync+"/"+flux.Binding]
		if doc == nil {
			return nil, errExport
		}
		pair[kind] = doc
	}
	return pair, nil
}

func bindingKey(o object) string {
	return field(o, "kind") + "/" + field(child(o, "metadata"), "namespace") + "/" + name(o)
}

func expectedBindings(c instance.Config) (map[string]object, error) {
	bindings := map[string]object{}
	for _, resource := range flux.BindingResources(c, nil, nil) {
		switch resource.Kind {
		case "GitRepository", "Kustomization", "OCIRepository", "HelmRelease":
		default:
			continue
		}
		raw, err := json.Marshal(resource)
		var doc object
		if err != nil || json.Unmarshal(raw, &doc) != nil {
			return nil, errExport
		}
		key := bindingKey(doc)
		if bindings[key] != nil {
			return nil, errExport
		}
		bindings[key] = doc
	}
	return bindings, nil
}

func matchesBinding(want, got object) bool {
	m := child(got, "metadata")
	if want == nil || !coreapi.UUID(field(m, "uid")) || field(m, "resourceVersion") == "" || m["deletionTimestamp"] != nil {
		return false
	}
	owned := false
	for _, entry := range array(m, "managedFields") {
		e, _ := entry.(object)
		fields := child(e, "fieldsV1")
		labels := child(fields, "f:metadata", "f:labels")
		if fields["f:spec"] == nil && labels["f:"+flux.OwnerLabel] == nil && labels["f:"+flux.InstanceLabel] == nil {
			continue
		}
		if e["manager"] != "chomage-bootstrap" || e["operation"] != "Update" || e["apiVersion"] != got["apiVersion"] ||
			e["fieldsType"] != "FieldsV1" || labels["f:"+flux.OwnerLabel] == nil || labels["f:"+flux.InstanceLabel] == nil {
			return false
		}
		spec := child(fields, "f:spec")
		for key := range child(want, "spec") {
			if spec["f:"+key] == nil {
				return false
			}
		}
		owned = true
	}
	// Only the defaults in the pinned schemas and the Flux finalizer.
	copy := maps.Clone(got)
	meta, spec := maps.Clone(m), maps.Clone(child(got, "spec"))
	if reflect.DeepEqual(meta["finalizers"], []any{"finalizers.fluxcd.io"}) {
		delete(meta, "finalizers")
	}
	if got["kind"] == "GitRepository" && spec["timeout"] == "60s" {
		delete(spec, "timeout")
	}
	if got["kind"] == "Kustomization" && spec["force"] == false {
		delete(spec, "force")
	}
	copy["metadata"], copy["spec"] = meta, spec
	return owned && equivalent(want, copy, field(want, "kind"))
}
