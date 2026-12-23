package delivery

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/validate/content"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const manager = "chomage-bootstrap"

type action struct {
	object               kubernetes.Object
	create               bool
	upgrade              bool
	uid, resourceVersion string
	patch                []kubernetes.Fields
	previousApproval     kubernetes.Fields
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
	if review := a.delegationReview(); review != "" {
		return review
	}
	if permissionObject(a.object) || userGrantObject(a.object) || a.object.Kind == "Role" && name == coreapi.DefaultSync+"/"+flux.Updater {
		if a.object.Kind == "Role" {
			rules, _ := json.Marshal(a.object.Fields["rules"])
			scope := "editor"
			if userGrantObject(a.object) {
				scope = "Kubernetes"
			}
			return "set " + scope + " rules for " + name + " to " + string(rules)
		}
		if a.object.Kind == "ClusterRoleBinding" {
			name = "ClusterRole " + a.object.Fields["roleRef"].(rbacv1.RoleRef).Name + " via " + name
		}
		subjects, _ := json.Marshal(a.object.Fields["subjects"])
		return "grant " + name + " to " + string(subjects)
	}
	if a.upgrade {
		return "extend Role " + name + " to manage Applications in this namespace"
	}
	if a.object.Kind == "RoleBinding" && name == coreapi.PlatformNamespace+"/"+flux.SelfUpdate {
		if a.object.Fields["subjects"] != nil {
			return "allow the operator to apply the bundle digest selected by Git writers"
		}
		if !a.create {
			return "revoke automatic platform updates"
		}
	}
	if !a.create && a.object.Kind == "OCIRepository" {
		for _, op := range a.patch {
			if op["path"] == "/spec/ref/digest" {
				return "pin the platform source " + name + " to " + fmt.Sprint(op["value"])
			}
		}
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
		// The named updater can own only ref.digest on the bootstrap source.
		if e["manager"] == flux.Operator && live["kind"] == "OCIRepository" &&
			field(live, "metadata", "namespace") == coreapi.PlatformNamespace && field(live, "metadata", "name") == coreapi.PlatformSource &&
			len(path) == 2 && path[0] == "spec" && path[1] == "ref" && reflect.DeepEqual(cur, kubernetes.Fields{"f:digest": kubernetes.Fields{}}) {
			found = true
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
	return kind == "GitRepository" || kind == "Kustomization" || kind == "OCIRepository"
}

// These are the defaults on the embedded Flux v2.10.2 v1 CRDs. An
// equivalent-looking field belonging to another kind is not a default.
func defaulted(kind, key string, value any) bool {
	switch kind {
	case "GitRepository":
		return key == "timeout" && value == "60s"
	case "Kustomization":
		return key == "force" && value == false
	}
	return false
}

// Keep unqualified keys and namespaces used for reconciliation, ownership
// or admission. Labels always stay in the comparison because of selectors.
func externalAnnotation(key string) bool {
	domain, _, qualified := strings.Cut(key, "/")
	if !qualified || len(content.IsLabelKey(key)) != 0 {
		return false
	}
	for _, reserved := range []string{"chomage.dev", "fluxcd.io", "helm.sh", "kubernetes.io", "k8s.io"} {
		if domain == reserved || strings.HasSuffix(domain, "."+reserved) {
			return false
		}
	}
	return true
}

// Normalize only the comparison copy. Repairs patch individual owned fields.
func comparable(o kubernetes.Object, want, live kubernetes.Fields) (kubernetes.Fields, error) {
	foreign := fmt.Errorf("refusing foreign or unverified %s %s", o.Kind, o.Metadata.Name)
	if !sameObject(o, live) || !coreapi.UUID(o.Metadata.Labels[flux.InstanceLabel]) ||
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
	for key := range o.Metadata.Annotations {
		if _, exists := child(meta, "annotations")[key]; exists && !owned(live, "metadata", "annotations", key) {
			return nil, foreign
		}
	}
	if annotations := child(meta, "annotations"); fluxKind(o.Kind) && annotations != nil {
		annotations = maps.Clone(annotations)
		maps.DeleteFunc(annotations, func(key string, value any) bool {
			_, required := o.Metadata.Annotations[key]
			_, text := value.(string)
			return !required && text && externalAnnotation(key)
		})
		if len(annotations) == 0 {
			delete(meta, "annotations")
		} else {
			meta["annotations"] = annotations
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
	case "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding", "CustomResourceDefinition":
		if !owned(live, "spec") {
			return nil, foreign
		}
		delete(got, "status")
	case "GitRepository", "OCIRepository", "Kustomization", "HelmRelease":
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
	case "Pod":
		if !owned(live, "spec", "containers") || !owned(live, "spec", "volumes") {
			return nil, foreign
		}
		// These fields are assigned by the API server or scheduler and grant
		// no control over container arguments, hooks, volumes or credentials.
		spec := maps.Clone(child(live, "spec"))
		if spec["serviceAccount"] == "default" {
			delete(spec, "serviceAccount")
		}
		if spec["schedulingGates"] == nil {
			delete(spec, "nodeName")
		}
		if spec["priority"] == float64(0) {
			delete(spec, "priority")
		}
		if spec["preemptionPolicy"] == "PreemptLowerPriority" {
			delete(spec, "preemptionPolicy")
		}
		if tolerations, ok := spec["tolerations"].([]any); ok {
			for _, toleration := range tolerations {
				t, _ := toleration.(kubernetes.Fields)
				if len(t) != 4 || t["operator"] != "Exists" || t["effect"] != "NoExecute" || t["tolerationSeconds"] != float64(300) ||
					t["key"] != "node.kubernetes.io/not-ready" && t["key"] != "node.kubernetes.io/unreachable" {
					return nil, foreign
				}
			}
			delete(spec, "tolerations")
		}
		got["spec"] = spec
		delete(got, "status")
	case "ConfigMap":
		// The editor publishes its ephemeral public certificate. Bootstrap
		// owns the named object and labels, never the rotating contents.
		switch {
		case o.Metadata.Namespace == flux.Editor && o.Metadata.Name == flux.EditorTLS:
			delete(got, "data")
		case o.Metadata.Namespace == coreapi.DefaultWorkloads && o.Metadata.Name == coreapi.RegistryApprovals:
			if !owned(live, "data") {
				return nil, foreign
			}
		default:
			return nil, foreign
		}
	case "Secret", "Role", "RoleBinding", "ClusterRole", "ClusterRoleBinding", "ServiceAccount":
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
	return compareObject(instance.Config{}, o, live)
}

func isRegistrySecret(name string) bool {
	return name == flux.RegistrySecret || strings.HasPrefix(name, flux.RegistrySecret+"-")
}

func compareObject(c instance.Config, o kubernetes.Object, live kubernetes.Fields) (*action, error) {
	if live == nil {
		// Check for an existing grant to revoke, without creating dormant RBAC.
		if o.Metadata.Namespace == coreapi.PlatformNamespace && o.Metadata.Name == flux.SelfUpdate && !c.Cluster.Operator.SelfUpdate {
			return nil, nil
		}
		return &action{object: o, create: true}, nil
	}
	want, err := declared(o)
	if err != nil {
		return nil, err
	}
	got, err := comparable(o, want, live)
	if err != nil {
		return nil, err
	}
	if reflect.DeepEqual(want, got) {
		return nil, nil
	}
	for _, prior := range []func(kubernetes.Object) (kubernetes.Object, bool){flux.BeforePackageResolution, flux.BeforeDelegation} {
		previous, ok := prior(o)
		if !ok {
			continue
		}
		before, err := declared(previous)
		if err != nil {
			return nil, err
		}
		if reflect.DeepEqual(before, got) {
			a := conditional(o, live)
			a.patch = append(a.patch,
				kubernetes.Fields{"op": "test", "path": "/spec", "value": before["spec"]},
				kubernetes.Fields{"op": "replace", "path": "/spec", "value": want["spec"]})
			return a, nil
		}
	}
	// Only upgrade the exact bootstrap-owned policy that also matched
	// platform updates. All other policy drift remains protected.
	if o.Kind == "ValidatingAdmissionPolicy" && o.Metadata.Name == flux.DefinitionSourcePolicy {
		spec := maps.Clone(child(want, "spec"))
		conditions, _ := spec["matchConditions"].([]any)
		if len(conditions) == 2 && reflect.DeepEqual(conditions[1], kubernetes.Fields{"name": "definition-source", "expression": flux.DefinitionSourceMatch}) {
			spec["matchConditions"] = conditions[:1]
			previous := maps.Clone(want)
			previous["spec"] = spec
			if reflect.DeepEqual(previous, got) {
				a := conditional(o, live)
				a.patch = append(a.patch, kubernetes.Fields{"op": "add", "path": "/spec/matchConditions/-", "value": conditions[1]})
				return a, nil
			}
		}
	}
	if o.Kind == "CustomResourceDefinition" {
		return upstreamUpgrade(o, want, got, live)
	}
	if o.Kind == "RoleBinding" && o.Metadata.Namespace == coreapi.PlatformNamespace && o.Metadata.Name == flux.SelfUpdate {
		op := kubernetes.Fields{"path": "/subjects"}
		if got["subjects"] == nil && want["subjects"] != nil {
			op["op"], op["value"] = "add", want["subjects"]
			got["subjects"] = want["subjects"]
		} else if want["subjects"] == nil && owned(live, "subjects") && reflect.DeepEqual(got["subjects"], []any{kubernetes.Fields{"kind": "ServiceAccount", "name": flux.Operator, "namespace": coreapi.OperatorNamespace}}) {
			op["op"] = "remove"
			delete(got, "subjects")
		}
		if reflect.DeepEqual(want, got) {
			a := conditional(o, live)
			a.patch = append(a.patch, op)
			return a, nil
		}
	}
	if o.Kind == "ConfigMap" && o.Metadata.Namespace == coreapi.DefaultWorkloads && o.Metadata.Name == coreapi.RegistryApprovals {
		if err := checkRegistryChanges(child(got, "data"), child(want, "data")); err != nil {
			return nil, err
		}
		previous := child(got, "data")
		got["data"] = want["data"]
		if reflect.DeepEqual(want, got) {
			a := conditional(o, live)
			a.previousApproval = previous
			a.patch = append(a.patch, kubernetes.Fields{"op": "replace", "path": "/data", "value": want["data"]})
			return a, nil
		}
	}
	if o.Kind == "Secret" && isRegistrySecret(o.Metadata.Name) && want["type"] == "kubernetes.io/dockerconfigjson" && len(child(got, "data")) == 1 && owned(live, "data", ".dockerconfigjson") {
		got["data"] = want["data"]
		if reflect.DeepEqual(want, got) {
			a := conditional(o, live)
			a.patch = append(a.patch, kubernetes.Fields{"op": "replace", "path": "/data", "value": want["data"]})
			return a, nil
		}
	}
	if o.Kind == "Role" && c.GitOps != nil && (permissionObject(o) && o.Metadata.Namespace == coreapi.DefaultSync || userGrantObject(o) ||
		o.Metadata.Name == flux.Updater && o.Metadata.Namespace == coreapi.DefaultSync && knownUpdaterEditorRules(got["rules"]) ||
		o.Metadata.Namespace == coreapi.DefaultWorkloads && knownRegistryReaderRules(o.Metadata.Name, want, got)) {
		got["rules"] = want["rules"]
		if reflect.DeepEqual(want, got) {
			a := conditional(o, live)
			a.patch = append(a.patch,
				kubernetes.Fields{"op": "test", "path": "/rules", "value": live["rules"]},
				kubernetes.Fields{"op": "replace", "path": "/rules", "value": want["rules"]})
			return a, nil
		}
	}
	if !fluxKind(o.Kind) {
		return nil, fmt.Errorf("protected %s %s drifted, inspect before repair", o.Kind, o.Metadata.Name)
	}
	a := conditional(o, live)
	spec := child(got, "spec")
	if o.Kind == "OCIRepository" && o.Metadata.Namespace == coreapi.PlatformNamespace && o.Metadata.Name == coreapi.PlatformSource {
		ref := maps.Clone(child(spec, "ref"))
		pin := field(want, "spec", "ref", "digest")
		change, err := fluxsource.DigestChange(field(ref, "digest"), pin)
		if err != nil {
			return nil, err
		}
		if change != nil {
			ref["digest"] = pin
			spec["ref"] = ref
			// While delegated, only the controller advances an existing pin.
			// Bootstrap still checks the entire source and observes convergence.
			if !c.Cluster.Operator.SelfUpdate {
				a.patch = append(a.patch, change)
			} else if reflect.DeepEqual(want, got) {
				return nil, nil
			}
		}
	}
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

// Bootstrap can change the platform grant and withdraw the Cluster read
// previously needed for delegation. Refuse any other change to the live Role.
func knownUpdaterEditorRules(live any) bool {
	for _, platform := range []bool{false, true} {
		role, err := declared(flux.UpdaterEditorRole(platform))
		if err != nil {
			return false
		}
		rules := role["rules"].([]any)
		if reflect.DeepEqual(live, rules) {
			return true
		}
		reads := rules[0].(kubernetes.Fields)
		reads["resources"] = append(reads["resources"].([]any), editorapi.GitResource(coreapi.Group, "clusters"))
		if reflect.DeepEqual(live, rules) {
			return true
		}
	}
	return false
}

// Both readers follow the set of named private registry credentials. The
// updater may also acquire the exact rule for its two Flux child resources.
func knownRegistryReaderRules(name string, want, got kubernetes.Fields) bool {
	if name != flux.Updater && name != flux.ImageReflector {
		return false
	}
	fixed := func(o kubernetes.Fields) []any {
		rules, _ := o["rules"].([]any)
		if len(rules) == 0 {
			return nil
		}
		last, _ := rules[len(rules)-1].(kubernetes.Fields)
		names, _ := last["resourceNames"].([]any)
		if len(names) == 0 || !reflect.DeepEqual(last, kubernetes.Fields{
			"apiGroups": []any{""}, "resources": []any{"secrets"}, "resourceNames": names, "verbs": []any{"get"},
		}) {
			return rules
		}
		for _, name := range names {
			value, _ := name.(string)
			registry, ok := strings.CutPrefix(value, coreapi.ChartSecret(""))
			if !ok || !coreapi.Name(registry) {
				return rules
			}
		}
		return rules[:len(rules)-1]
	}
	desired, live := fixed(want), fixed(got)
	if reflect.DeepEqual(desired, live) {
		return true
	}
	return name == flux.Updater && len(desired) == len(live)+1 &&
		reflect.DeepEqual(desired[:len(live)], live) &&
		reflect.DeepEqual(desired[len(live)], kubernetes.Fields{
			"apiGroups": []any{"image.toolkit.fluxcd.io"}, "resources": []any{"imagerepositories", "imagepolicies"},
			"verbs": []any{"get", "list", "watch", "create", "update", "delete"},
		})
}
