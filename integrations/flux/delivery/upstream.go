package delivery

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"reflect"
	"strings"

	"go.yaml.in/yaml/v3"
	crdv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/scheme"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	upstreamSource = "chomage.dev/upstream-source"
	upstreamDigest = "chomage.dev/upstream-digest"
	upstreamSpec   = "chomage.dev/upstream-spec"
)

var errUpstream = errors.New("expected a single namespaced upstream CRD with only its name and any required Kubernetes approval URL")

// The protected community groups require a separately reviewed upstream
// approval. The URL is evidence to show the reviewer, never a URL to fetch.
func upstreamGroup(group string, metadata kubernetes.Fields) bool {
	// Even delegated platform names belong to the public provider path.
	if strings.HasSuffix(group, ".chomage.dev") || scheme.Scheme.IsGroupRegistered(group) || group == crdv1.GroupName || group == "apiregistration.k8s.io" {
		return false
	}
	if catalog.ExternalGroup(group) {
		return len(metadata) == 1
	}
	if !strings.HasSuffix(group, ".k8s.io") && !strings.HasSuffix(group, ".kubernetes.io") {
		return false
	}
	annotations := child(metadata, "annotations")
	u, err := url.Parse(field(annotations, crdv1.KubeAPIApprovedAnnotation))
	return len(metadata) == 2 && len(annotations) == 1 && err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Path != "" && u.RawQuery == "" && u.Fragment == ""
}

func upstreamObject(c instance.Config, name, uid string, file []byte) (kubernetes.Object, error) {
	var obj kubernetes.Fields
	dec := yaml.NewDecoder(bytes.NewReader(file))
	if dec.Decode(&obj) != nil || dec.Decode(new(any)) != io.EOF || len(obj) != 4 {
		return kubernetes.Object{}, errUpstream
	}
	crd, err := catalog.NamespacedDefinition(obj)
	if err != nil {
		return kubernetes.Object{}, err
	}
	if !upstreamGroup(crd.Spec.Group, child(obj, "metadata")) || crd.Spec.Versions[0].Subresources != nil && crd.Spec.Versions[0].Subresources.Scale != nil {
		return kubernetes.Object{}, errUpstream
	}
	pin := c.Applications[name]
	repository, ok := c.Registries[pin.Package.Registry].Path(pin.Package)
	if !ok || !coreapi.UUID(uid) || !coreapi.Digest(pin.Digest) || pin.Namespace != "" && pin.Namespace != coreapi.IsolatedNamespace {
		return kubernetes.Object{}, errUpstream
	}
	crdv1.SetDefaults_CustomResourceDefinitionSpec(&crd.Spec)
	o := kubernetes.Resource(crd.APIVersion, crd.Kind, "", crd.Name, kubernetes.Fields{"spec": crd.Spec})
	o.Metadata.Labels = map[string]string{coreapi.ApplicationLabel: name, coreapi.ApplicationUIDLabel: uid, coreapi.RegistryLabel: pin.Package.Registry}
	want, err := declared(o)
	if err != nil {
		return kubernetes.Object{}, err
	}
	o.Metadata.Annotations = map[string]string{upstreamSource: repository, upstreamDigest: pin.Digest, upstreamSpec: specHash(want)}
	maps.Copy(o.Metadata.Annotations, crd.Annotations)
	return flux.Owned(c, []kubernetes.Object{o})[0], nil
}

func specHash(obj kubernetes.Fields) string {
	raw, _ := json.Marshal(obj["spec"])
	return fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
}

// A schema change can prune stored data. Allow descriptions and optional
// properties on closed objects only. Never remove fields, change validations,
// modify conversion or migrate stored versions in a chart update.
func compatibleSchema(previous, next kubernetes.Fields) bool {
	if previous == nil || next == nil {
		return false
	}
	oldProperties, newProperties := child(previous, "properties"), child(next, "properties")
	if len(newProperties) > len(oldProperties) && (previous["type"] != "object" || previous["additionalProperties"] != nil || previous["x-kubernetes-preserve-unknown-fields"] == true) {
		return false
	}
	for name := range oldProperties {
		if !compatibleSchema(child(oldProperties, name), child(newProperties, name)) {
			return false
		}
	}
	for name := range newProperties {
		if oldProperties[name] == nil && child(newProperties, name)["default"] != nil {
			return false
		}
	}
	old, want := maps.Clone(previous), maps.Clone(next)
	for _, key := range []string{"description", "properties"} {
		delete(old, key)
		delete(want, key)
	}
	return reflect.DeepEqual(old, want)
}

func schemaOf(o kubernetes.Fields) kubernetes.Fields {
	versions, _ := child(o, "spec")["versions"].([]any)
	if len(versions) != 1 {
		return nil
	}
	version, _ := versions[0].(kubernetes.Fields)
	return child(child(version, "schema"), "openAPIV3Schema")
}

func upstreamUpgrade(o kubernetes.Object, want, got, live kubernetes.Fields) (*action, error) {
	blocked := fmt.Errorf("upstream definition %s changed outside the approved upgrade scope", o.Metadata.Name)
	annotations := maps.Clone(child(child(got, "metadata"), "annotations"))
	if !coreapi.Digest(field(annotations, upstreamDigest)) || annotations[upstreamDigest] == o.Metadata.Annotations[upstreamDigest] || annotations[upstreamSpec] != specHash(got) {
		return nil, blocked
	}
	a := conditional(o, live)
	for _, key := range []string{upstreamDigest, upstreamSpec} {
		annotations[key] = o.Metadata.Annotations[key]
		a.patch = append(a.patch, kubernetes.Fields{"op": "replace", "path": "/metadata/annotations/" + strings.ReplaceAll(key, "/", "~1"), "value": annotations[key]})
	}
	child(got, "metadata")["annotations"] = annotations
	if !reflect.DeepEqual(got["spec"], want["spec"]) {
		got = runtime.DeepCopyJSON(got)
		previous, next := schemaOf(got), schemaOf(want)
		if !compatibleSchema(previous, next) {
			return nil, blocked
		}
		clear(previous)
		maps.Copy(previous, next)
		a.patch = append(a.patch, kubernetes.Fields{"op": "replace", "path": "/spec/versions/0/schema/openAPIV3Schema", "value": next})
	}
	if !reflect.DeepEqual(got, want) {
		return nil, blocked
	}
	return a, nil
}
