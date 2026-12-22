package controllers

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/versions"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// Version pins the embedded Flux install manifests.
const Version = versions.Flux

const (
	namespace           = "flux-system"
	manager             = "chomage-flux-install"
	exportAnnotation    = "chomage.dev/flux-export"
	namespaceAnnotation = "chomage.dev/flux-namespace-uid"
	baseHash            = "f8e39343a89a19a860f456604e1add8c9b72068cf9d91d2745b9d221a33610d4"
	helmHash            = "808f5c8ccdae6bcddb24aa68df058edd1fe7079c2b96aa76c481d08ec8a0f4fa"
	imageHash           = "f653369cb807e5da4ba4f65b076a84952718da2c910a8bedbb95d2d9cfcf0054"
)

var errExport = errors.New("invalid embedded Flux " + Version + " controller manifests")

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

// Generated with Flux v2.10.2 install --export for source-controller,
// kustomize-controller and optionally helm-controller, with the control-plane
// taint tolerated. Verify the original uncompressed exports before use.
//
//go:embed base.yaml.gz
var baseManifest []byte

//go:embed helm.yaml.gz
var helmManifest []byte

// The updater ships its own namespace-scoped reflector. Bootstrap installs
// only its two upstream CRDs, independently of the shared controller grants.
// Add --components-extra=image-reflector-controller to the Helm export in
// README.md and keep the first two additional documents before compression:
// awk '/^---$/{n++} n>25 && n<28' | gzip -n -9 > image.yaml.gz
//
//go:embed image.yaml.gz
var imageManifest []byte

func manifests(ctx context.Context, uid string, helm bool) ([]object, error) {
	docs, err := export(ctx, uid, helm)
	if err != nil || !helm || !distribution.Includes("updater") {
		return docs, err
	}
	images, err := unpack(imageManifest, uid, imageHash, 2, false)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(docs, func(o object) bool { return o["kind"] == "ServiceAccount" })
	return slices.Insert(docs, i, images...), nil
}

func imageCRD(o object) bool {
	return o["kind"] == "CustomResourceDefinition" && child(o, "spec")["group"] == "image.toolkit.fluxcd.io"
}

func export(ctx context.Context, uid string, helm bool) ([]object, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if helm {
		return unpack(helmManifest, uid, helmHash, 25, true)
	}
	return unpack(baseManifest, uid, baseHash, 22, false)
}

func unpack(data []byte, uid, hash string, count int, helm bool) ([]object, error) {
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, errExport
	}
	defer r.Close()
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, errExport
	}
	return decode(raw, uid, hash, count, helm)
}

func decode(raw []byte, uid, hash string, count int, helm bool) ([]object, error) {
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
