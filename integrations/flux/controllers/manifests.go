package controllers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/applications/flux"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// Version pins both the local CLI and its embedded install manifests.
const Version = "v2.10.2"

const (
	namespace           = "flux-system"
	manager             = "chomage-flux-install"
	exportAnnotation    = "chomage.dev/flux-export"
	namespaceAnnotation = "chomage.dev/flux-namespace-uid"
	baseHash            = "f8e39343a89a19a860f456604e1add8c9b72068cf9d91d2745b9d221a33610d4"
	helmHash            = "808f5c8ccdae6bcddb24aa68df058edd1fe7079c2b96aa76c481d08ec8a0f4fa"
)

var errExport = errors.New("expected the pinned Flux v2.10.2 CLI and embedded controller manifests")

type object = kubernetes.Fields

func child(o object, keys ...string) object {
	for _, k := range keys {
		o, _ = o[k].(object)
	}
	return o
}
func field(o object, key string) string { s, _ := o[key].(string); return s }
func array(o object, key string) []any  { a, _ := o[key].([]any); return a }
func name(o object) string              { return field(child(o, "metadata"), "name") }
func id(o object) string                { return field(o, "kind") + "/" + name(o) }

// Namespace, policy and schema first. The accounts exist before their
// bindings. Deployments come last, after all CRDs have been established.
var order = []string{
	"Namespace", "NetworkPolicy", "ResourceQuota", "CustomResourceDefinition",
	"ServiceAccount", "Service", "ClusterRole", "ClusterRoleBinding", "Deployment",
}

func export(ctx context.Context, uid string, helm bool) ([]object, error) {
	env := []string{"HOME=/nonexistent", "KUBECONFIG=/dev/null", "LC_ALL=C"}
	version, err := command(ctx, "flux", env, nil, "--version")
	if err != nil || strings.TrimSpace(string(version)) != "flux version "+strings.TrimPrefix(Version, "v") {
		return nil, errExport
	}
	components := "source-controller,kustomize-controller"
	if helm {
		components += ",helm-controller"
	}
	// Do not pass --version, which can select a remote download. Never
	// use the in-place install or upgrade path of the Flux executable.
	raw, err := command(ctx, "flux", env, nil, "install", "--export",
		"--components="+components, "--toleration-keys=node-role.kubernetes.io/control-plane")
	if err != nil {
		return nil, errExport
	}
	return decode(raw, uid, helm)
}

func decode(raw []byte, uid string, helm bool) ([]object, error) {
	hash, count := baseHash, 22
	if helm {
		hash, count = helmHash, 25
	}
	if fmt.Sprintf("%x", sha256.Sum256(raw)) != hash {
		return nil, errExport
	}
	var result []object
	d := yaml.NewDecoder(bytes.NewReader(raw))
	d.KnownFields(true)
	for {
		var resource kubernetes.Object
		err := d.Decode(&resource)
		if err == io.EOF {
			break
		}
		m := &resource.Metadata
		if err != nil || !slices.Contains(order, resource.Kind) || m.Labels["app.kubernetes.io/version"] != Version ||
			m.Labels["app.kubernetes.io/instance"] != namespace || m.Namespace != "" && m.Namespace != namespace {
			return nil, errExport
		}
		m.Labels[flux.OwnerLabel] = flux.Owner
		m.Labels[flux.InstanceLabel] = uid
		if m.Annotations == nil {
			m.Annotations = map[string]string{}
		}
		m.Annotations[exportAnnotation] = "sha256:" + hash
		// Normalize number and map types to match Kubernetes JSON replies.
		b, err := json.Marshal(resource)
		var o object
		if err != nil || json.Unmarshal(b, &o) != nil || !restrict(o, helm) {
			return nil, errExport
		}
		result = append(result, o)
	}
	if len(result) != count {
		return nil, errExport
	}
	slices.SortStableFunc(result, func(a, b object) int {
		return slices.Index(order, field(a, "kind")) - slices.Index(order, field(b, "kind"))
	})
	return result, nil
}

// The upstream export binds several service accounts even when their
// controllers are omitted. Only grant the selected subjects. Keep tenant
// reconciliation scoped to an explicit account or the unprivileged default.
func restrict(o object, helm bool) bool {
	switch o["kind"] {
	case "ClusterRoleBinding":
		var selected []any
		for _, subject := range array(o, "subjects") {
			s, _ := subject.(object)
			if s["kind"] != "ServiceAccount" || s["namespace"] != namespace {
				return false
			}
			if s["name"] == "source-controller" || s["name"] == "kustomize-controller" || helm && s["name"] == "helm-controller" {
				selected = append(selected, s)
			}
		}
		o["subjects"] = selected
		return len(selected) != 0
	case "Deployment":
		containers := array(child(o, "spec", "template", "spec"), "containers")
		if len(containers) != 1 {
			return false
		}
		c, _ := containers[0].(object)
		if child(c, "resources", "requests")["memory"] != "64Mi" {
			return false
		}
		if name(o) == "kustomize-controller" || name(o) == "helm-controller" {
			args := append(array(c, "args"), "--no-cross-namespace-refs=true", "--default-service-account=default")
			if name(o) == "kustomize-controller" {
				args = append(args, "--no-remote-bases=true")
			}
			c["args"] = args
		}
	}
	return true
}
