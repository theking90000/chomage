package controllers

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

var (
	errForeign  = errors.New("foreign or changed Flux resources, refusing to adopt or upgrade")
	errIdentity = errors.New("cluster or Flux namespace identity changed or unavailable")
)

type snapshot struct {
	uids          map[string]string
	missing       []object
	pending       string
	schemaPending bool
}

func (s snapshot) namespaceUID() string {
	return s.uids["Namespace/"+namespace]
}

func checkUID(ctx context.Context, k cluster, systemUID, nsUID string) error {
	for _, ns := range []struct{ name, uid string }{{"kube-system", systemUID}, {namespace, nsUID}} {
		if ns.uid == "" {
			continue
		}
		o, err := k.get(ctx, collections["Namespace"]+"/"+ns.name)
		m := child(o, "metadata")
		if err != nil || o["kind"] != "Namespace" || o["apiVersion"] != "v1" || m["name"] != ns.name || m["uid"] != ns.uid || m["deletionTimestamp"] != nil {
			return errIdentity
		}
	}
	return nil
}

func list(ctx context.Context, k cluster, path, kind string) ([]object, error) {
	parts := strings.SplitN(path, "/", 5)
	var version string
	switch {
	case len(parts) >= 4 && parts[0] == "" && parts[1] == "api" && parts[2] != "" && parts[3] != "":
		version = parts[2]
	case len(parts) == 5 && parts[0] == "" && parts[1] == "apis" && parts[2] != "" && parts[3] != "" && parts[4] != "":
		version = parts[2] + "/" + parts[3]
	default:
		return nil, errAPI
	}
	doc, err := k.get(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("listing %s resources, %w", kind, err)
	}
	items := array(doc, "items")
	m := child(doc, "metadata")
	if doc["apiVersion"] != version || doc["kind"] != kind+"List" || items == nil || m == nil || m["continue"] != nil && m["continue"] != "" {
		return nil, errAPI
	}
	result := make([]object, 0, len(items))
	for _, item := range items {
		o, ok := item.(object)
		if !ok || name(o) == "" || o["kind"] != nil && o["kind"] != kind || o["apiVersion"] != nil && o["apiVersion"] != doc["apiVersion"] {
			return nil, errAPI
		}
		// Native lists commonly omit per-item type metadata.
		o["kind"], o["apiVersion"] = kind, doc["apiVersion"]
		result = append(result, o)
	}
	return result, nil
}

func relevant(o object) bool {
	if child(o, "metadata", "labels")["app.kubernetes.io/part-of"] == "flux" {
		return true
	}
	switch o["kind"] {
	case "Namespace":
		return name(o) == namespace
	case "Deployment":
		return child(o, "metadata")["namespace"] == namespace ||
			slices.Contains([]string{"source-controller", "kustomize-controller", "helm-controller", "notification-controller", "image-reflector-controller", "image-automation-controller", "source-watcher"}, name(o))
	case "CustomResourceDefinition":
		return strings.HasSuffix(name(o), ".fluxcd.io")
	case "ClusterRoleBinding", "ClusterRole":
		for _, subject := range array(o, "subjects") {
			s, _ := subject.(object)
			if s["namespace"] == namespace {
				return true
			}
		}
		return strings.HasSuffix(name(o), "-flux-system")
	case "ServiceAccount":
		return name(o) != "default"
	default:
		return true
	}
}

func established(o object) bool {
	for _, condition := range array(child(o, "status"), "conditions") {
		c, _ := condition.(object)
		if c["type"] == "Established" && c["status"] == "True" {
			return true
		}
	}
	return false
}

func ready(o object) (bool, error) {
	switch o["kind"] {
	case "CustomResourceDefinition":
		return established(o), nil
	case "Deployment":
		var d appsv1.Deployment
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(o, &d); err != nil {
			return false, errAPI
		}
		complete, failed := kubernetes.DeploymentRollout(&d)
		if failed {
			return false, fmt.Errorf("%s rollout exceeded its progress deadline", id(o))
		}
		return complete, nil
	}
	return true, nil
}

// Select the one served storage version declared by the pinned export.
// Neither live discovery nor a failed list can select a fallback version.
func storageVersion(spec object) (string, error) {
	var version string
	seen := map[string]bool{}
	for _, entry := range array(spec, "versions") {
		v, _ := entry.(object)
		name := field(v, "name")
		served, hasServed := v["served"].(bool)
		storage, hasStorage := v["storage"].(bool)
		if !coreapi.Name(name) || seen[name] || !hasServed || !hasStorage {
			return "", errExport
		}
		seen[name] = true
		if storage {
			if !served || version != "" {
				return "", errExport
			}
			version = name
		}
	}
	if version == "" {
		return "", errExport
	}
	return version, nil
}

func resourcesFor(ctx context.Context, k cluster, crd object) ([]object, error) {
	spec := child(crd, "spec")
	version, err := storageVersion(spec)
	if err != nil {
		return nil, err
	}
	names := child(spec, "names")
	group, kind, plural := field(spec, "group"), field(names, "kind"), field(names, "plural")
	if kind == "" || !coreapi.Name(plural) {
		return nil, errExport
	}
	for label := range strings.SplitSeq(group, ".") {
		if !coreapi.Name(label) {
			return nil, errExport
		}
	}
	path := "/apis/" + group + "/" + version + "/" + plural
	return list(ctx, k, path, kind)
}

func inventory(ctx context.Context, k cluster, uid string) (map[string]object, error) {
	if !coreapi.UUID(uid) || checkUID(ctx, k, uid, "") != nil {
		return nil, errIdentity
	}
	live := map[string]object{}
	for _, kind := range order {
		path := collections[kind]
		if kind == "Deployment" {
			// A second controller installation in a different namespace can
			// also reconcile the shared, cluster-wide Flux custom resources.
			path = "/apis/apps/v1/deployments"
		} else if strings.Contains(path, "/namespaces/") && live["Namespace/"+namespace] == nil {
			continue
		}
		items, err := list(ctx, k, path, kind)
		if err != nil {
			return nil, err
		}
		for _, o := range items {
			if !relevant(o) {
				continue
			}
			if live[id(o)] != nil || !owns(o) {
				return nil, fmt.Errorf("%s is duplicated or lacks verified ownership, %w", id(o), errForeign)
			}
			live[id(o)] = o
		}
	}
	return live, nil
}

func inspectInitial(ctx context.Context, k cluster, c instance.Config, live map[string]object, docs []object) (snapshot, error) {
	s := snapshot{uids: make(map[string]string)}
	if len(live) > 0 && live["Namespace/"+namespace] == nil {
		return s, fmt.Errorf("missing Flux namespace for surviving resources, %w", errForeign)
	}
	nsUID := field(child(live["Namespace/"+namespace], "metadata"), "uid")
	for _, doc := range docs {
		o := live[id(doc)]
		if o == nil {
			s.missing = append(s.missing, doc)
			continue
		}
		if diff := mismatch(bind(doc, nsUID), o, field(doc, "kind")); diff != "" {
			return s, fmt.Errorf("%s differs at %q, %w", id(doc), diff, errForeign)
		}
		s.uids[id(doc)] = field(child(o, "metadata"), "uid")
		complete, err := ready(o)
		if err != nil {
			return s, err
		}
		if !complete && (s.pending == "" || doc["kind"] == "CustomResourceDefinition") {
			s.pending = "waiting for " + id(doc)
			s.schemaPending = o["kind"] == "CustomResourceDefinition"
		}
	}
	if len(live) != len(s.uids) {
		return s, fmt.Errorf("expected %d matching Flux resources, found %d, %w", len(s.uids), len(live), errForeign)
	}
	// Adding the updater's schemas alone activates no controller or grant.
	// Existing Helm installations can already have active Application releases.
	if len(live) != 0 && slices.ContainsFunc(s.missing, func(o object) bool { return !imageCRD(o) }) {
		// A repair may encounter the Git and operator bindings we installed.
		// Never activate a controller over an unknown reconciliation.
		expected, err := expectedBindings(c)
		if err != nil {
			return s, err
		}
		for _, doc := range docs {
			if doc["kind"] != "CustomResourceDefinition" || !established(live[id(doc)]) {
				continue
			}
			items, err := resourcesFor(ctx, k, doc)
			if err != nil {
				return s, err
			}
			kind := field(child(doc, "spec", "names"), "kind")
			for _, item := range items {
				key := bindingKey(item)
				if !matchesBinding(expected[key], item) {
					return s, fmt.Errorf("unexpected %s reconciliation during Flux repair, %w", kind, errForeign)
				}
				delete(expected, key)
			}
		}
		return s, checkPods(ctx, k, live)
	}
	return s, nil
}

// A pre-existing pod must not inherit controller privileges when the
// service accounts or role bindings are created.
func checkPods(ctx context.Context, k cluster, live map[string]object) error {
	pods, err := list(ctx, k, "/api/v1/namespaces/flux-system/pods", "Pod")
	if err != nil {
		return err
	}
	for _, pod := range pods {
		sa := field(child(pod, "spec"), "serviceAccountName")
		if live["Deployment/"+sa] == nil || child(pod, "metadata", "labels")["app"] != sa {
			return errForeign
		}
	}
	return nil
}
