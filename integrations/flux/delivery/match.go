package delivery

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"

	"github.com/theking90000/chomage/applications/flux"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/flux/controllers"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const manager = "chomage-bootstrap"

type action struct {
	object               kubernetes.Object
	create               bool
	upgrade              bool
	uid, resourceVersion string
	patch                []kubernetes.Fields
}

func (a action) description() string {
	op := "repair"
	if a.create {
		op = "create"
	}
	name := a.object.Metadata.Name
	if ns := a.object.Metadata.Namespace; ns != "" {
		name = ns + "/" + name
	}
	if a.upgrade {
		return "extend Role " + name + " to manage Applications in this namespace"
	}
	if a.object.Kind == "RoleBinding" && name == intent.OperatorNamespace+"/"+flux.SelfUpdate {
		if a.object.Fields["subjects"] != nil {
			return "authorize Git writers to select the operator image digest (--allow-operator-self-update)"
		}
		if !a.create {
			return "revoke operator image updates"
		}
	}
	if !a.create && a.object.Kind == "HelmRelease" {
		for _, op := range a.patch {
			if op["path"] == imagePath {
				return "install the trusted bootstrap image on HelmRelease " + name
			}
		}
		return "enable Flux install and upgrade retries every minute for HelmRelease " + name
	}
	if a.object.Kind == "HelmRepository" {
		name += " for " + field(a.object.Fields, "spec", "url")
	}
	if a.object.Kind == "Role" && a.object.Metadata.Name == releaseAccount {
		name += " to manage workloads, network policies, Services, ConfigMaps and Helm storage Secrets, and read Pods and Events"
	}
	return op + " " + a.object.Kind + " " + name
}

// Managed fields provide workflow evidence on a trusted API server.
// Require one exclusive Update owner for every authority-bearing field.
func owned(live kubernetes.Fields, path ...string) bool {
	entries, _ := child(live, "metadata")["managedFields"].([]any)
	found := false
	for _, item := range entries {
		e, ok := item.(map[string]any)
		if !ok {
			return false
		}
		cur := child(e, "fieldsV1")
		for _, part := range path {
			cur = child(cur, "f:"+part)
		}
		if cur == nil {
			continue
		}
		if e["operation"] != "Update" || e["apiVersion"] != live["apiVersion"] || e["fieldsType"] != "FieldsV1" || e["subresource"] != nil {
			return false
		}
		// Ignore the operator's single leaf while checking that bootstrap
		// still owns the rest of the system release's values.
		if e["manager"] == flux.Operator && live["kind"] == "HelmRelease" && field(live, "metadata", "namespace") == intent.OperatorNamespace &&
			field(live, "metadata", "name") == flux.Operator && len(path) == 2 && path[0] == "spec" && path[1] == "values" &&
			reflect.DeepEqual(cur, kubernetes.Fields{"f:image": kubernetes.Fields{"f:digest": kubernetes.Fields{}}}) {
			continue
		}
		if found || e["manager"] != manager {
			return false
		}
		found = true
	}
	return found
}

func declared(o kubernetes.Object) (kubernetes.Fields, error) {
	b, err := json.Marshal(o)
	if err != nil {
		return nil, errors.New("cannot serialize binding")
	}
	defer clear(b)
	var want kubernetes.Fields
	if json.Unmarshal(b, &want) != nil {
		return nil, errors.New("invalid generated binding")
	}
	return want, nil
}

func fluxKind(kind string) bool {
	return kind == "GitRepository" || kind == "Kustomization" || kind == "HelmRepository" || kind == "OCIRepository"
}

// These are the defaults on the embedded Flux v2.10.2 v1 CRDs. An
// equivalent-looking field belonging to another kind is not a default.
func defaulted(kind, key string, value any) bool {
	switch kind {
	case "GitRepository":
		return key == "timeout" && value == "60s"
	case "Kustomization":
		return key == "force" && value == false
	case "HelmRepository":
		return key == "provider" && value == "generic"
	}
	return false
}

// Strip only documented server-owned fields and exact admission defaults.
// All remaining keys, including nested references and metadata, must match.
func comparable(o kubernetes.Object, want, live kubernetes.Fields) (kubernetes.Fields, error) {
	foreign := fmt.Errorf("refusing foreign or unverified %s %s", o.Kind, o.Metadata.Name)
	if !sameObject(o, live) || !intent.UUID(o.Metadata.Labels[flux.InstanceLabel]) ||
		o.Metadata.Labels[flux.OwnerLabel] != flux.Owner {
		return nil, foreign
	}
	got := maps.Clone(live)
	meta := maps.Clone(child(live, "metadata"))
	labels := maps.Clone(child(meta, "labels"))
	for key, val := range o.Metadata.Labels {
		if labels[key] != val || !owned(live, "metadata", "labels", key) {
			return nil, foreign
		}
	}
	for _, key := range []string{"managedFields", "resourceVersion", "creationTimestamp", "uid", "generation"} {
		delete(meta, key)
	}
	switch o.Kind {
	case "Namespace":
		if labels["kubernetes.io/metadata.name"] == o.Metadata.Name {
			delete(labels, "kubernetes.io/metadata.name")
		}
		if reflect.DeepEqual(got["spec"], kubernetes.Fields{"finalizers": []any{"kubernetes"}}) {
			delete(got, "spec")
		}
		if field(live, "status", "phase") != "Active" {
			return nil, foreign
		}
		delete(got, "status")
	case "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding":
		if !owned(live, "spec") {
			return nil, foreign
		}
		delete(got, "status")
	case "CustomResourceDefinition":
		if !owned(live, "spec") || !controllers.MatchesSpec(o.Kind, child(want, "spec"), child(live, "spec")) {
			return nil, foreign
		}
		got["spec"] = want["spec"]
		delete(got, "status")
	case "GitRepository", "HelmRepository", "OCIRepository", "Kustomization", "HelmRelease":
		generation, ok := child(live, "metadata")["generation"].(float64)
		if !ok || generation < 1 || generation != float64(int64(generation)) {
			return nil, foreign
		}
		if reflect.DeepEqual(meta["finalizers"], []any{"finalizers.fluxcd.io"}) {
			delete(meta, "finalizers")
		}
		spec := maps.Clone(child(live, "spec"))
		for key, val := range spec {
			if _, known := child(want, "spec")[key]; !known && defaulted(o.Kind, key, val) {
				delete(spec, key)
			}
		}
		for key := range child(want, "spec") {
			if !owned(live, "spec", key) {
				return nil, foreign
			}
		}
		got["spec"] = spec
		delete(got, "status")
	case "Secret", "Role", "RoleBinding", "ServiceAccount":
		for key := range o.Fields {
			if o.Kind == "RoleBinding" && o.Metadata.Name == flux.SelfUpdate && key == "subjects" && live[key] == nil {
				continue
			}
			if !owned(live, key) {
				return nil, foreign
			}
		}
	default:
		return nil, foreign
	}
	meta["labels"] = labels
	got["metadata"] = meta
	return got, nil
}

func conditional(o kubernetes.Object, live kubernetes.Fields) *action {
	a := &action{object: o, uid: field(live, "metadata", "uid"), resourceVersion: field(live, "metadata", "resourceVersion")}
	a.patch = []kubernetes.Fields{
		{"op": "test", "path": "/metadata/uid", "value": a.uid},
		{"op": "test", "path": "/metadata/resourceVersion", "value": a.resourceVersion},
	}
	return a
}

func inspect(o kubernetes.Object, live kubernetes.Fields) (*action, error) {
	return client{}.inspect(o, live)
}

func (k client) inspect(o kubernetes.Object, live kubernetes.Fields) (*action, error) {
	if live == nil {
		// Check for an existing grant to revoke, without creating dormant RBAC.
		if o.Metadata.Namespace == intent.OperatorNamespace && o.Metadata.Name == flux.SelfUpdate && !k.config.Cluster.Operator.SelfUpdate {
			return nil, nil
		}
		return &action{object: o, create: true}, nil
	}
	want, err := declared(o)
	if err != nil {
		return nil, err
	}
	got, err := comparable(o, want, live)
	if err != nil && o.Kind == "CustomResourceDefinition" && o.Metadata.Name == "clusters.chomage.dev" {
		// Upgrade only a fully owned, exact pre-selfUpdate Cluster schema.
		versions, _ := child(want, "spec")["versions"].([]any)
		if len(versions) != 1 {
			return nil, err
		}
		props, _ := versions[0].(kubernetes.Fields)
		for _, name := range []string{"schema", "openAPIV3Schema", "properties", "spec", "properties"} {
			props = child(props, name)
		}
		operator := props["operator"]
		delete(props, "operator")
		if old, e := comparable(o, want, live); e == nil && reflect.DeepEqual(old, want) && operator != nil {
			a := conditional(o, live)
			a.patch = append(a.patch, kubernetes.Fields{"op": "add", "path": "/spec/versions/0/schema/openAPIV3Schema/properties/spec/properties/operator", "value": operator})
			return a, nil
		}
	}
	if err != nil {
		return nil, err
	}
	if reflect.DeepEqual(want, got) {
		return nil, nil
	}
	if o.Kind == "RoleBinding" && o.Metadata.Namespace == intent.OperatorNamespace && o.Metadata.Name == flux.SelfUpdate {
		op := kubernetes.Fields{"path": "/subjects"}
		if got["subjects"] == nil && want["subjects"] != nil {
			op["op"], op["value"] = "add", want["subjects"]
			got["subjects"] = want["subjects"]
		} else if want["subjects"] == nil && owned(live, "subjects") && reflect.DeepEqual(got["subjects"], []any{kubernetes.Fields{"kind": "ServiceAccount", "name": flux.Operator, "namespace": intent.OperatorNamespace}}) {
			op["op"] = "remove"
			delete(got, "subjects")
		}
		if reflect.DeepEqual(want, got) {
			a := conditional(o, live)
			a.patch = append(a.patch, op)
			return a, nil
		}
	}
	if o.Kind == "Secret" && o.Metadata.Name == flux.RegistrySecret && want["type"] == "kubernetes.io/dockerconfigjson" && len(child(got, "data")) == 1 && owned(live, "data", ".dockerconfigjson") {
		got["data"] = want["data"]
		if reflect.DeepEqual(want, got) {
			a := conditional(o, live)
			a.patch = append(a.patch, kubernetes.Fields{"op": "replace", "path": "/data", "value": want["data"]})
			return a, nil
		}
	}
	if o.Kind == "HelmRelease" && o.Metadata.Namespace == intent.OperatorNamespace && o.Metadata.Name == flux.Operator {
		// Bootstrap seeds the pinned binary and restores it on revocation.
		// During delegation, leave every subsequent image to the operator.
		a := conditional(o, live)
		spec := child(got, "spec")
		current := field(spec, "values", "image", "digest")
		seed := field(want, "spec", "values", "image", "digest")
		if current != seed && intent.Digest(current) {
			if k.config.Cluster.Operator.SelfUpdate && current != intent.PreviousOperatorDigest {
				child(child(child(want, "spec"), "values"), "image")["digest"] = current
			} else {
				a.patch = append(a.patch, kubernetes.Fields{"op": "replace", "path": imagePath, "value": seed})
				values := maps.Clone(child(spec, "values"))
				image := maps.Clone(child(values, "image"))
				image["digest"] = seed
				values["image"] = image
				spec["values"] = values
			}
		}
		for _, phase := range []string{"install", "upgrade"} {
			current := child(spec, phase)
			strategy := child(child(want, "spec"), phase)["strategy"]
			if _, present := current["strategy"]; present || current == nil || strategy == nil {
				continue
			}
			a.patch = append(a.patch, kubernetes.Fields{"op": "add", "path": "/spec/" + phase + "/strategy", "value": strategy})
			updated := maps.Clone(current)
			updated["strategy"] = strategy
			spec[phase] = updated
		}
		if reflect.DeepEqual(want, got) {
			if len(a.patch) == 2 {
				return nil, nil
			}
			return a, nil
		}
	}
	if !fluxKind(o.Kind) {
		return nil, fmt.Errorf("protected %s %s drifted, inspect before repair", o.Kind, o.Metadata.Name)
	}
	a := conditional(o, live)
	spec := child(got, "spec")
	for _, key := range []string{"interval", "timeout"} {
		desired, ok := child(want, "spec")[key]
		if !ok || desired == spec[key] {
			continue
		}
		old, ok := spec[key].(string)
		if !ok || old == "" {
			return nil, errors.New("missing timing precondition")
		}
		a.patch = append(a.patch, kubernetes.Fields{"op": "replace", "path": "/spec/" + key, "value": desired})
		spec[key] = desired
	}
	if len(a.patch) == 2 || !reflect.DeepEqual(want, got) {
		return nil, errors.New("binding change outside the approved repair scope")
	}
	return a, nil
}
